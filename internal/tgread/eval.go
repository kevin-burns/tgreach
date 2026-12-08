package tgread

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/ext/tryfunc"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
	"github.com/zclconf/go-cty/cty/function/stdlib"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

// Static evaluation of the Terragrunt expressions that decide WHERE things are: include paths,
// terraform.source, dependency config_path, read_terragrunt_config arguments. Only functions
// whose result depends on the file tree are provided; anything else (get_env, run_cmd,
// dependency outputs) leaves the expression unevaluable, and callers must then fail loudly.
//
// Context (Terragrunt docs, hcl/functions/find_in_parent_folders): find_in_parent_folders runs
// in the context of the unit even inside an included file, and searches from the folder above
// the unit. get_terragrunt_dir is the unit's directory. In a file read with
// read_terragrunt_config, get_terragrunt_dir is that file's directory.

// fsView resolves paths under directories that Terragrunt would generate (a stack's or a
// unit's generated directory is a copy of its source directory) to where the files are now.
type fsView struct{ maps [][2]string } // {generated dir, source dir}

func (v fsView) with(gen, src string) fsView {
	if gen == src {
		return v
	}
	m := append([][2]string{{gen, src}}, v.maps...) // innermost first
	return fsView{maps: m}
}

// real is p itself if it exists, else its counterpart in a source directory.
func (v fsView) real(p string) string {
	if _, err := os.Stat(p); err == nil {
		return p
	}
	for _, m := range v.maps {
		if rel, err := filepath.Rel(m[0], p); err == nil && rel != ".." && !strings.HasPrefix(rel, "../") {
			if c := v.real(filepath.Join(m[1], rel)); c != "" {
				if _, err := os.Stat(c); err == nil {
					return c
				}
			}
		}
	}
	return p
}

func (v fsView) exists(p string) bool { _, err := os.Stat(v.real(p)); return err == nil }

// evalScope is where an expression is evaluated.
type evalScope struct {
	fs      fsView
	unitDir string               // the unit: find_in_parent_folders, relative paths
	tgDir   string               // get_terragrunt_dir
	fileDir string               // get_parent_terragrunt_dir: the file holding the expression
	locals  map[string]cty.Value // locals of that file; unknown (DynamicVal) when not static
	values  cty.Value            // stack values for a stack unit or nested stack; NilVal if none
	include cty.Value            // include.NAME.locals of the unit's includes; NilVal if none
	paths   map[string]cty.Value // in a stack file: unit.<name>.path, stack.<name>.path
	iter    map[string]cty.Value // each / count of the expanded block being read; nil if none
	// get_parent_terragrunt_dir: in an included file it is that file's own directory
	// (included=true); in the unit's file it is the include's directory, selected by label
	// when there are several (includeDirs; "" for an unlabelled include).
	included    bool
	includeDirs map[string]string
	depth       int // read_terragrunt_config nesting guard
}

func (s evalScope) ctx() *hcl.EvalContext { return s.ctxWith(nil) }

// ctxWith adds variables (placeholders for unknown roots) to the evaluation context.
func (s evalScope) ctxWith(extra map[string]cty.Value) *hcl.EvalContext {
	str := func(f func(args []cty.Value) (string, error), params ...function.Parameter) function.Function {
		return function.New(&function.Spec{
			Params: params,
			Type:   function.StaticReturnType(cty.String),
			Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
				r, err := f(args)
				if err != nil {
					return cty.NilVal, err
				}
				return cty.StringVal(r), nil
			},
		})
	}
	p := func(name string) function.Parameter { return function.Parameter{Name: name, Type: cty.String} }
	findParent := function.New(&function.Spec{
		VarParam: &function.Parameter{Name: "args", Type: cty.String},
		Type:     function.StaticReturnType(cty.String),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			name := "terragrunt.hcl" // legacy default of the zero-argument form
			if len(args) > 0 {
				name = args[0].AsString()
			}
			for d := filepath.Dir(s.unitDir); ; d = filepath.Dir(d) {
				if s.fs.exists(filepath.Join(d, name)) {
					return cty.StringVal(filepath.Join(d, name)), nil
				}
				if d == filepath.Dir(d) {
					break
				}
			}
			if len(args) > 1 {
				return args[1], nil
			}
			return cty.NilVal, fmt.Errorf("find_in_parent_folders: %q not found above %s", name, s.unitDir)
		},
	})
	readConfig := function.New(&function.Spec{
		VarParam: &function.Parameter{Name: "args", Type: cty.DynamicPseudoType},
		Type:     function.StaticReturnType(cty.DynamicPseudoType),
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			if len(args) == 0 || args[0].Type() != cty.String {
				return cty.NilVal, fmt.Errorf("read_terragrunt_config: path must be a string")
			}
			path := s.abs(args[0].AsString())
			if !s.fs.exists(path) && len(args) > 1 {
				return args[1], nil
			}
			return readConfigValue(path, s)
		},
	})
	// incFn is a function of the include's directory, selected as Terragrunt does: in an
	// included file it is that file's own directory; in the unit's file the include named
	// by the label, the only include, or the unit itself when there is none.
	incFn := func(name string, f func(inc string) string) function.Function {
		return function.New(&function.Spec{
			VarParam: &function.Parameter{Name: "name", Type: cty.String},
			Type:     function.StaticReturnType(cty.String),
			Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
				if s.included {
					return cty.StringVal(f(s.fileDir)), nil
				}
				if len(args) > 0 {
					d, ok := s.includeDirs[args[0].AsString()]
					if !ok {
						return cty.NilVal, fmt.Errorf("%s: no include %q", name, args[0].AsString())
					}
					return cty.StringVal(f(d)), nil
				}
				switch len(s.includeDirs) {
				case 0:
					return cty.StringVal(f(s.unitDir)), nil
				case 1:
					for _, d := range s.includeDirs {
						return cty.StringVal(f(d)), nil
					}
				}
				return cty.NilVal, fmt.Errorf("%s: several includes, pass a label", name)
			},
		})
	}
	vars := map[string]cty.Value{"local": cty.ObjectVal(s.locals)}
	if s.values != cty.NilVal {
		vars["values"] = s.values
	}
	if s.include != cty.NilVal {
		vars["include"] = s.include
	}
	for k, v := range s.paths {
		vars[k] = v
	}
	for k, v := range s.iter {
		vars[k] = v
	}
	for k, v := range extra {
		vars[k] = v
	}
	return &hcl.EvalContext{
		Variables: vars,
		Functions: map[string]function.Function{
			"find_in_parent_folders":    findParent,
			"read_terragrunt_config":    readConfig,
			"get_terragrunt_dir":        str(func([]cty.Value) (string, error) { return s.tgDir, nil }),
			"get_parent_terragrunt_dir": incFn("get_parent_terragrunt_dir", func(inc string) string { return inc }),
			// Relative paths between the unit and the include (Terragrunt docs; checked with
			// terragrunt render 1.2.3, testdata/relinc). Without an include both are ".".
			"path_relative_to_include": incFn("path_relative_to_include", func(inc string) string {
				return relPath(inc, s.unitDir)
			}),
			"path_relative_from_include": incFn("path_relative_from_include", func(inc string) string {
				return relPath(s.unitDir, inc)
			}),
			"get_repo_root": str(func([]cty.Value) (string, error) {
				for d := s.unitDir; ; d = filepath.Dir(d) {
					if _, err := os.Stat(filepath.Join(d, ".git")); err == nil {
						return d, nil
					}
					if d == filepath.Dir(d) {
						return "", fmt.Errorf("get_repo_root: no .git above %s", s.unitDir)
					}
				}
			}),
			"get_original_terragrunt_dir": str(func([]cty.Value) (string, error) { return s.unitDir, nil }),
			"file": str(func(a []cty.Value) (string, error) {
				// Relative to the file holding the call (observed: ai-answers env/root.hcl reads
				// ./common/provider.tf from env/common under terragrunt render). The unit's
				// directory is a fallback; if both exist the answer is ambiguous: error.
				name := a[0].AsString()
				cands := []string{name}
				if !filepath.IsAbs(name) {
					cands = []string{filepath.Join(s.fileDir, name), filepath.Join(s.unitDir, name)}
				}
				var found []string
				for _, c := range cands {
					if s.fs.exists(c) && (len(found) == 0 || found[0] != c) {
						found = append(found, c)
					}
				}
				switch len(found) {
				case 0:
					return "", fmt.Errorf("file(%q): not found", name)
				case 2:
					return "", fmt.Errorf("file(%q): ambiguous, exists under %s and %s", name, s.fileDir, s.unitDir)
				}
				b, err := fsread.Read(s.fs.real(found[0]), fsread.MaxConfig)
				return string(b), err
			}, p("path")),
			"dirname":    str(func(a []cty.Value) (string, error) { return filepath.Dir(a[0].AsString()), nil }, p("path")),
			"basename":   str(func(a []cty.Value) (string, error) { return filepath.Base(a[0].AsString()), nil }, p("path")),
			"abspath":    str(func(a []cty.Value) (string, error) { return s.abs(a[0].AsString()), nil }, p("path")),
			"format":     stdlib.FormatFunc,
			"join":       stdlib.JoinFunc,
			"split":      stdlib.SplitFunc,
			"lower":      stdlib.LowerFunc,
			"upper":      stdlib.UpperFunc,
			"replace":    stdlib.ReplaceFunc,
			"trimprefix": stdlib.TrimPrefixFunc,
			"trimsuffix": stdlib.TrimSuffixFunc,
			"trimspace":  stdlib.TrimSpaceFunc,
			"element":    stdlib.ElementFunc,
			"lookup":     stdlib.LookupFunc,
			"merge":      stdlib.MergeFunc,
			"concat":     stdlib.ConcatFunc,
			"coalesce":   stdlib.CoalesceFunc,
			"try":        tryfunc.TryFunc, // unknown arguments give unknown, never the fallback
			"can":        tryfunc.CanFunc,
			"jsonencode": stdlib.JSONEncodeFunc,
			"jsondecode": stdlib.JSONDecodeFunc,
			"compact":    stdlib.CompactFunc,
			"distinct":   stdlib.DistinctFunc,
			"flatten":    stdlib.FlattenFunc,
			"keys":       stdlib.KeysFunc,
			"values":     stdlib.ValuesFunc,
			"length":     stdlib.LengthFunc,
			"contains":   stdlib.ContainsFunc,
			"formatlist": stdlib.FormatListFunc,
			"sort":       stdlib.SortFunc,
			"chomp":      stdlib.ChompFunc,
			"indent":     stdlib.IndentFunc,
			"tostring":   stdlib.MakeToFunc(cty.String),
			"tonumber":   stdlib.MakeToFunc(cty.Number),
			"tobool":     stdlib.MakeToFunc(cty.Bool),
			"tolist":     stdlib.MakeToFunc(cty.List(cty.DynamicPseudoType)),
			"toset":      stdlib.MakeToFunc(cty.Set(cty.DynamicPseudoType)),
			"tomap":      stdlib.MakeToFunc(cty.Map(cty.DynamicPseudoType)),
		},
	}
}

func (s evalScope) abs(p string) string {
	if filepath.IsAbs(p) {
		return filepath.Clean(p)
	}
	return filepath.Join(s.unitDir, p)
}

// evalString evaluates expr to a string, or errors.
func (s evalScope) evalString(expr hclsyntax.Expression) (string, error) {
	v, d := expr.Value(s.ctx())
	if d.HasErrors() {
		return "", fmt.Errorf("%s", d.Error())
	}
	if !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return "", fmt.Errorf("%s:%d: not a static string", expr.Range().Filename, expr.Range().Start.Line)
	}
	return v.AsString(), nil
}

// fileLocals evaluates every locals attribute of body that can be evaluated statically,
// to a fixed point (locals may refer to each other in any order).
func fileLocals(body *hclsyntax.Body, s evalScope) map[string]cty.Value {
	known := map[string]cty.Value{}
	attrs := map[string]*hclsyntax.Attribute{}
	for _, b := range body.Blocks {
		if b.Type == "locals" {
			for k, a := range b.Body.Attributes {
				attrs[k] = a
			}
		}
	}
	// Bounded: each round must add a local, so len(attrs)+1 rounds suffice.
	for round, progress := 0, true; progress && round <= len(attrs); round++ {
		progress = false
		for k, a := range attrs {
			if _, done := known[k]; done {
				continue
			}
			s.locals = known
			v, d := a.Expr.Value(s.ctx())
			if !d.HasErrors() && v.IsWhollyKnown() {
				known[k] = v
				progress = true
			}
		}
	}
	// A local that exists but is not static is unknown, not absent: try(local.x, default)
	// must not silently take the default.
	for k := range attrs {
		if _, ok := known[k]; !ok {
			known[k] = cty.DynamicVal
		}
	}
	return known
}

// readConfigValue is read_terragrunt_config's static result: {locals = ...} with the
// statically known locals of the file. inputs and dependency are not values we can know.
func readConfigValue(path string, outer evalScope) (cty.Value, error) {
	if outer.depth > 8 {
		return cty.NilVal, fmt.Errorf("read_terragrunt_config: nesting too deep at %s", path)
	}
	body, err := parse(outer.fs.real(path))
	if err != nil {
		return cty.NilVal, err
	}
	s := evalScope{fs: outer.fs, unitDir: outer.unitDir, tgDir: filepath.Dir(path), fileDir: filepath.Dir(path), depth: outer.depth + 1}
	return cty.ObjectVal(map[string]cty.Value{"locals": cty.ObjectVal(fileLocals(body, s))}), nil
}

// evalWithPlaceholders evaluates a string expression in which some references are unknown
// (dependency outputs, values, get_env inside the reference tree) by substituting placeholder
// strings, so the structure of generated Terraform can be read. It refuses when a placeholder
// could change the structure: inside a condition, comparison, arithmetic, for, index or splat.
// It returns the text and the traversals that were replaced.
func (s evalScope) evalWithPlaceholders(expr hclsyntax.Expression) (string, []hcl.Traversal, error) {
	unknown := map[string]bool{}
	var replaced []hcl.Traversal
	for _, t := range expr.Variables() {
		root := t.RootName()
		if root == "local" && len(t) >= 2 {
			if a, ok := t[1].(hcl.TraverseAttr); ok {
				if v, ok := s.locals[a.Name]; ok && v.IsWhollyKnown() {
					continue
				}
			}
		}
		unknown[root] = true
		replaced = append(replaced, t)
	}
	// Environment-dependent functions that return a value (not configuration text) get a
	// placeholder too: get_env("TG_REGION", "...") inside a generated provider block is common
	// (seen on first contact with a public estate). run_cmd and sops_decrypt_file stay unknown:
	// their output can be arbitrary text, so the unit stays unreadable.
	external := map[string]bool{}
	_ = hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		if c, ok := n.(*hclsyntax.FunctionCallExpr); ok && placeholderFuncs[c.Name] {
			external[c.Name] = true
		}
		return nil
	})
	var unsafe error
	_ = hclsyntax.VisitAll(expr, func(n hclsyntax.Node) hcl.Diagnostics {
		var sub hclsyntax.Expression
		switch e := n.(type) {
		case *hclsyntax.ConditionalExpr:
			sub = e.Condition
		case *hclsyntax.BinaryOpExpr:
			sub = e
		case *hclsyntax.UnaryOpExpr:
			sub = e
		case *hclsyntax.ForExpr:
			sub = e.CollExpr
		case *hclsyntax.IndexExpr:
			sub = e.Key
		case *hclsyntax.SplatExpr:
			sub = e
		}
		if sub != nil && unsafe == nil {
			_ = hclsyntax.VisitAll(sub, func(m hclsyntax.Node) hcl.Diagnostics {
				if c, ok := m.(*hclsyntax.FunctionCallExpr); ok && external[c.Name] && unsafe == nil {
					unsafe = fmt.Errorf("%s:%d: %s() decides the structure", sub.Range().Filename, sub.Range().Start.Line, c.Name)
				}
				return nil
			})
			for _, t := range sub.Variables() {
				for _, r := range replaced {
					if t.RootName() == r.RootName() {
						unsafe = fmt.Errorf("%s:%d: unknown %s decides the structure", sub.Range().Filename, sub.Range().Start.Line, t.RootName())
					}
				}
			}
		}
		return nil
	})
	if unsafe != nil {
		return "", nil, unsafe
	}
	// Build nested objects with a placeholder at every replaced path.
	tree := map[string]any{}
	n := 0
	for _, t := range replaced {
		parts := traversalParts(t)
		if len(parts) != len(t) {
			return "", nil, fmt.Errorf("unknown reference with a non-string index")
		}
		m := tree
		for i, p := range parts {
			if i == len(parts)-1 {
				if _, isMap := m[p].(map[string]any); isMap {
					return "", nil, fmt.Errorf("unknown %s used both whole and by attribute", p)
				}
				n++
				m[p] = fmt.Sprintf("GSPLACEHOLDER%d", n)
				break
			}
			next, ok := m[p].(map[string]any)
			if !ok {
				if _, leaf := m[p]; leaf {
					return "", nil, fmt.Errorf("unknown %s used both whole and by attribute", p)
				}
				next = map[string]any{}
				m[p] = next
			}
			m = next
		}
	}
	extra := map[string]cty.Value{}
	for root, v := range tree {
		val := toCty(v)
		if root == "local" {
			merged := map[string]cty.Value{}
			for k, lv := range s.locals {
				merged[k] = lv
			}
			for it := val.ElementIterator(); it.Next(); {
				k, e := it.Element()
				merged[k.AsString()] = e
			}
			val = cty.ObjectVal(merged)
		}
		extra[root] = val
	}
	ctx := s.ctxWith(extra)
	for name := range external {
		n++
		ph := cty.StringVal(fmt.Sprintf("GSPLACEHOLDER%d", n))
		ctx.Functions[name] = function.New(&function.Spec{
			VarParam: &function.Parameter{Name: "args", Type: cty.DynamicPseudoType, AllowNull: true},
			Type:     function.StaticReturnType(cty.String),
			Impl:     func([]cty.Value, cty.Type) (cty.Value, error) { return ph, nil },
		})
	}
	v, d := expr.Value(ctx)
	if d.HasErrors() {
		return "", nil, fmt.Errorf("%s", d.Error())
	}
	if !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
		return "", nil, fmt.Errorf("not a string")
	}
	return v.AsString(), replaced, nil
}

// placeholderFuncs: Terragrunt functions whose result comes from the environment and is a
// value, not configuration text (Terragrunt docs, hcl/functions).
var placeholderFuncs = map[string]bool{
	"get_env": true, "get_platform": true, "get_terraform_command": true,
	"get_aws_account_id": true, "get_aws_account_alias": true,
	"get_aws_caller_identity_arn": true, "get_aws_caller_identity_user_id": true,
}

func toCty(v any) cty.Value {
	switch x := v.(type) {
	case string:
		return cty.StringVal(x)
	case map[string]any:
		m := map[string]cty.Value{}
		for k, e := range x {
			m[k] = toCty(e)
		}
		return cty.ObjectVal(m)
	}
	return cty.NilVal
}

// evalValues evaluates a stack block's values in the stack's scope: an object with every key
// that has a static value, and unknown for the rest. exprs["*"] is a non-literal values.
func (s evalScope) evalValues(exprs map[string]hclsyntax.Expression) cty.Value {
	if e, ok := exprs["*"]; ok {
		v, d := e.Value(s.ctx())
		if d.HasErrors() || !v.IsKnown() || (!v.Type().IsObjectType() && !v.Type().IsMapType()) {
			return cty.DynamicVal
		}
		return v
	}
	m := map[string]cty.Value{}
	for k, e := range exprs {
		v, d := e.Value(s.ctx())
		if d.HasErrors() || !v.IsWhollyKnown() {
			v = cty.DynamicVal
		}
		m[k] = v
	}
	return cty.ObjectVal(m)
}

// relPath is the slash-separated path from dir "from" to "to"; "." when they are the same.
func relPath(from, to string) string {
	r, err := filepath.Rel(from, to)
	if err != nil {
		return to
	}
	return filepath.ToSlash(r)
}
