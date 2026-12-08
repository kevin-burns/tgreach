package hclread

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

// fileFuncs read a file (or, for fileset, list a directory) named by their first argument.
// The file's content is part of the value, though the expression text does not change when
// the file does: a policy.json or a template edited on its own is a configuration change.
var fileFuncs = map[string]bool{
	"file": true, "filebase64": true, "templatefile": true, "fileexists": true,
	"filemd5": true, "filesha1": true, "filesha256": true, "filesha512": true,
	"filebase64sha256": true, "filebase64sha512": true, "fileset": true,
}

// maxDirFiles bounds the files hashed for one directory; past it the hash is unknown.
const maxDirFiles = 100000

// DirCache holds directory hashes by absolute path and whether configuration files count.
type DirCache struct{ m map[string]string }

// NewDirCache returns an empty cache.
func NewDirCache() *DirCache { return &DirCache{m: map[string]string{}} }

// withReads is hash h combined with the content of every file node reads. A path is
// evaluated in s: path.module, path.root, path.cwd, a few string functions, the module's locals
// and, in a child module, its variables (see pathParts). Configuration files (.tf, .hcl, ...)
// are left out of the fallbacks: their own nodes carry their changes.
func (l *loader) withReads(h string, s *pathScope, node hclsyntax.Node, typ string) string {
	if h == "" || node == nil {
		return h
	}
	var parts []string
	if body, ok := node.(*hclsyntax.Body); ok {
		parts = append(parts, l.providerReads(s, body, typ)...)
	}
	_ = hclsyntax.VisitAll(node, func(n hclsyntax.Node) hcl.Diagnostics {
		c, ok := n.(*hclsyntax.FunctionCallExpr)
		if !ok || !fileFuncs[c.Name] || len(c.Args) == 0 {
			return nil
		}
		parts = append(parts, l.pathParts(s, c.Args[0], c.Name == "fileset")...)
		return nil
	})
	if len(parts) == 0 {
		return h
	}
	for _, p := range parts {
		if p == "" {
			return ""
		}
	}
	sort.Strings(parts)
	sum := sha256.Sum256([]byte(h + "\x00" + strings.Join(parts, "\x00")))
	return hex.EncodeToString(sum[:])[:16]
}

// pathParts is the content a path expression names. A path that evaluates is that file (or,
// asDir, everything under it). A path that is another block's own output file
// (archive_file.output_path) is skipped: that block's hash covers what it is made from, and
// the edge carries the change. A path with an unknown part (a root module variable,
// each.value, a module output) is covered by every file under the directory of its known
// prefix, and with no usable prefix by every non-configuration file under the bounds and the
// root module's directory: seeded when any of them changes, never silently missed.
func (l *loader) pathParts(s *pathScope, e hclsyntax.Expression, asDir bool) []string {
	ctx := s.ctx(e)
	if v, d := e.Value(ctx); !d.HasErrors() && v.IsKnown() && !v.IsNull() && v.Type() == cty.String {
		p := l.abs(s.dir, v.AsString())
		if asDir {
			return []string{l.dirHash(p)}
		}
		return []string{l.fileEntry(p)}
	}
	if writtenOnly(e) {
		return nil
	}
	if t, ok := e.(*hclsyntax.ScopeTraversalExpr); ok && len(t.Traversal) == 2 {
		// A bare local.x or var.x: the expression it stands for, where it is written, so a
		// conditional there is read as its two results.
		switch name := names(t.Traversal)[1]; t.Traversal.RootName() {
		case "local":
			if x, ok := s.locals[name]; ok && !s.walking[name] {
				s.walking[name] = true
				defer delete(s.walking, name)
				return l.pathParts(s, x, asDir)
			}
		case "var":
			if s.call != nil {
				if x, ok := s.call.args[name]; ok {
					return l.pathParts(s.call.scope, x, asDir)
				}
			}
		}
	}
	if c, ok := e.(*hclsyntax.ConditionalExpr); ok {
		// The value is one of the two results, whichever the condition picks.
		return append(l.pathParts(s, c.TrueResult, asDir), l.pathParts(s, c.FalseResult, asDir)...)
	}
	if prefix, ok := knownPrefix(e, ctx); ok {
		return []string{l.dirHash(l.abs(s.dir, prefix))}
	}
	var parts []string
	for _, b := range append([]string{l.root}, l.bounds...) {
		parts = append(parts, l.treeHash(b))
	}
	return parts
}

// writtenPaths: attributes naming a file the block itself writes from its own configuration
// (with data./resource. stripped). Only these may be skipped as a path's source.
var writtenPaths = map[string]bool{
	"archive_file.output_path": true, "local_file.filename": true, "local_sensitive_file.filename": true,
}

// writtenOnly: every reference in e is a writtenPaths attribute.
func writtenOnly(e hclsyntax.Expression) bool {
	vs := e.Variables()
	for _, t := range vs {
		p := names(t)
		if len(p) > 0 && (p[0] == "data" || p[0] == "resource") {
			p = p[1:]
		}
		if len(p) < 3 || !writtenPaths[p[0]+"."+p[2]] {
			return false
		}
	}
	return len(vs) > 0
}

// providerReads: attributes whose value names a file or directory the provider itself reads
// (Terraform never sees the content, so no function call marks it). Only these, by block type
// ("data." for data sources): a path attribute the provider WRITES (archive_file.output_path,
// resource local_file.filename) must not count, or a build artifact would seed its resource
// on every run.
var providerReadAttrs = map[string][]string{
	"archive_file":                 {"source_dir", "source_file"},
	"data.archive_file":            {"source_dir", "source_file"},
	"data.local_file":              {"filename"},
	"data.local_sensitive_file":    {"filename"},
	"aws_lambda_function":          {"filename"},
	"aws_lambda_layer_version":     {"filename"},
	"aws_s3_object":                {"source"},
	"aws_s3_bucket_object":         {"source"},
	"google_storage_bucket_object": {"source"},
	"azurerm_storage_blob":         {"source"},
	"helm_release":                 {"chart"},
}

// providerReads covers the provider-read attributes of a block of type typ, each as a
// directory (a file or a directory both work).
func (l *loader) providerReads(s *pathScope, body *hclsyntax.Body, typ string) []string {
	var parts []string
	for _, name := range providerReadAttrs[typ] {
		a, ok := body.Attributes[name]
		if !ok {
			continue
		}
		if _, remote := body.Attributes["repository"]; remote && typ == "helm_release" {
			// A chart from a repository, not a local directory. No fixture shows a
			// difference (a chart name is rarely also a local path): no negative control.
			continue
		}
		parts = append(parts, l.pathParts(s, a.Expr, true)...)
	}
	return parts
}

// pathScope is what a path expression in one module may refer to.
type pathScope struct {
	dir, root string
	locals    map[string]hclsyntax.Expression
	// vars: every value var.* can have in this module. nil in the root module, whose
	// variables tfvars, TF_VAR_ and -var may set: unknown there.
	vars    map[string]cty.Value
	call    *callSite // the call this module was loaded from (nil: root module)
	memo    map[string]cty.Value
	busy    map[string]bool // locals being evaluated
	walking map[string]bool // locals being followed by pathParts
}

// callSite is a module call's arguments and the caller's scope they are written in.
type callSite struct {
	args  map[string]hclsyntax.Expression
	scope *pathScope
}

func (l *loader) newScope(dir string, locals map[string]hclsyntax.Expression, vars map[string]cty.Value, call *callSite) *pathScope {
	if a, err := filepath.Abs(dir); err == nil {
		dir = a
	}
	return &pathScope{dir: dir, root: l.root, locals: locals, vars: vars, call: call,
		memo: map[string]cty.Value{}, busy: map[string]bool{}, walking: map[string]bool{}}
}

// local is the value of local.name, unknown when it does not evaluate here.
func (s *pathScope) local(name string) cty.Value {
	if v, ok := s.memo[name]; ok {
		return v
	}
	e, ok := s.locals[name]
	if !ok || s.busy[name] {
		return cty.DynamicVal
	}
	s.busy[name] = true
	v, d := e.Value(s.ctx(e))
	delete(s.busy, name)
	if d.HasErrors() {
		v = cty.DynamicVal
	}
	s.memo[name] = v
	return v
}

// ctx is the evaluation context for e: path.*, the string functions, and the locals and
// variables e refers to (unknown when they do not resolve).
func (s *pathScope) ctx(e hcl.Expression) *hcl.EvalContext {
	locals, vars := map[string]cty.Value{}, map[string]cty.Value{}
	for _, t := range e.Variables() {
		p := names(t)
		if len(p) < 2 {
			continue
		}
		switch p[0] {
		case "local":
			locals[p[1]] = s.local(p[1])
		case "var":
			v, ok := s.vars[p[1]]
			if !ok {
				v = cty.DynamicVal
			}
			vars[p[1]] = v
		}
	}
	return &hcl.EvalContext{
		Variables: map[string]cty.Value{
			"path": cty.ObjectVal(map[string]cty.Value{
				"module": cty.StringVal(s.dir), "root": cty.StringVal(s.root), "cwd": cty.StringVal(s.root),
			}),
			"local": cty.ObjectVal(locals), "var": cty.ObjectVal(vars),
		},
		Functions: map[string]function.Function{
			"format": stdlib.FormatFunc, "join": stdlib.JoinFunc, "lower": stdlib.LowerFunc,
			"upper": stdlib.UpperFunc, "replace": stdlib.ReplaceFunc, "trimsuffix": stdlib.TrimSuffixFunc,
			"trimprefix": stdlib.TrimPrefixFunc,
		},
	}
}

func (l *loader) abs(dir, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(l.root, p) // Terraform resolves relative paths from the working directory
	}
	return filepath.Clean(p)
}

// key is p relative to the root module, so the two sides of a blast (one read from a
// temporary directory) agree.
func (l *loader) key(p string) string {
	if r, err := filepath.Rel(l.root, p); err == nil {
		return filepath.ToSlash(r)
	}
	return p
}

func (l *loader) fileEntry(p string) string {
	sum, err := fsread.Hash(p)
	switch {
	case errors.Is(err, fsread.ErrNotRegular):
		return l.key(p) + "=not-a-regular-file" // a device or FIFO: never read, it could block
	case err != nil:
		return l.key(p) + "=absent" // fileexists and try(file(...)) read absence as a value
	}
	return l.key(p) + "=" + sum
}

func (l *loader) dirHash(dir string) string { return l.walkHash(dir, false) }

// treeHash is dirHash without configuration files, cached: the fallback for an unknown path.
func (l *loader) treeHash(dir string) string { return l.walkHash(dir, true) }

// configExt: files tgreach parses itself; their changes are seeded by their own nodes.
var configExt = map[string]bool{".tf": true, ".tofu": true, ".hcl": true}

// walkHash covers every file under dir (or dir itself when it is a file), skipping
// .terraform, .terragrunt-cache, .terragrunt-stack and .git. Too many files: "" (unknown).
func (l *loader) walkHash(dir string, skipConfig bool) string {
	if a, err := filepath.Abs(dir); err == nil {
		dir = a
	}
	ck := dir
	if skipConfig {
		ck += "\x00tree"
	}
	if h, ok := l.cache.m[ck]; ok {
		return h
	}
	var entries []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // a missing directory lists nothing; recorded below as empty
		}
		if d.IsDir() {
			switch d.Name() {
			case ".terraform", ".terragrunt-cache", ".terragrunt-stack", ".git":
				return filepath.SkipDir
			}
			return nil
		}
		if skipConfig && (configExt[filepath.Ext(p)] || strings.HasSuffix(p, ".tf.json")) {
			return nil
		}
		if len(entries) >= maxDirFiles {
			return fs.SkipAll
		}
		entries = append(entries, l.fileEntry(p))
		return nil
	})
	h := ""
	if err == nil && len(entries) < maxDirFiles {
		// Keyed relative to dir itself: the bounds are the same tree on both sides of a blast.
		for i, e := range entries {
			entries[i] = strings.TrimPrefix(e, l.key(dir)+"/")
		}
		sum := sha256.Sum256([]byte(strings.Join(entries, "\x00")))
		h = "dir:" + hex.EncodeToString(sum[:])
	}
	l.cache.m[ck] = h
	return h
}

// knownPrefix is the directory part of a path expression's static start: for
// "${path.module}/policies/${var.name}.json" it is <module>/policies. ok is false when the
// expression starts with an unknown value.
func knownPrefix(e hclsyntax.Expression, ctx *hcl.EvalContext) (string, bool) {
	t, ok := e.(*hclsyntax.TemplateExpr)
	if !ok {
		return "", false
	}
	var sb strings.Builder
	for _, part := range t.Parts {
		v, d := part.Value(ctx)
		if d.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
			break
		}
		sb.WriteString(v.AsString())
	}
	s := sb.String()
	if s == "" {
		return "", false
	}
	if !strings.HasSuffix(s, "/") {
		s = filepath.Dir(s) // "policies/app-" -> "policies"
	}
	return s, true
}
