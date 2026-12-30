// Package hclread is an adapter: it reads Terraform/OpenTofu configuration (a module tree on
// disk) with hashicorp/hcl/v2 and translates it into graph nodes and edges.
//
// It parses HCL itself instead of reading plan JSON, because plan JSON omits locals, dynamic
// blocks, lifecycle (replace_triggered_by), moved/import/removed and provider wiring.
// It needs no provider schema: every
// reference is collected syntactically from every expression in a block, nested blocks
// included.
//
// Soundness rule: when something cannot be analysed precisely (a module whose source is not
// on disk, a module call's for_each/count), the reader widens instead of guessing, and the
// graph records the widening.
package hclread

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/kevin-burns/tgreach/internal/graph"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

// Moved is a moved block: targeting To requires targeting From as well.
type Moved struct {
	Unit, Module, From, To string
}

// Result carries what the graph does not model but callers need.
type Result struct {
	Moved []Moved
	// Missing lists what could not be read and became one opaque node: module calls whose
	// local source directory does not exist ("module.a: ../x"; Terraform itself would fail on
	// them) and configuration files in a syntax we do not parse (.tf.json, .tofu).
	Missing []string
	// Calls: every module call read, with its source.
	Calls []Call
}

// Call is a module call and where its source was found.
type Call struct {
	ID     graph.ID // the module call node
	Source string   // the source argument as written ("" when it is not a literal string)
	Dir    string   // the absolute directory read for it; "" when none was (an opaque node)
}

// Extra is configuration that is not in the module's own files but belongs to it, e.g. a
// provider block Terragrunt generates. Name is used in positions only.
type Extra struct {
	Name string
	Src  []byte
}

// LoadModule reads the module tree rooted at dir as the root module of unit.
func LoadModule(g *graph.Graph, unit, dir string, extra []Extra) (Result, error) {
	return LoadModuleWith(g, unit, dir, extra, ReadOptions{})
}

// ReadOptions bound what a file read with an unknown path (file(var.x)) may read.
type ReadOptions struct {
	// Bounds: directories such a file is assumed to lie in (a live tree), besides the root
	// module's own directory. Every non-configuration file under them is part of the
	// reading node's content hash.
	Bounds []string
	// Cache shares directory hashes between modules loaded from one tree (nil: none).
	Cache *DirCache
	// Only: the files of the root module's directory to read; nil reads every one. For a
	// module downloaded by Terragrunt, whose working directory also holds the unit's copied
	// and generated files.
	Only []string
}

// LoadModuleWith is LoadModule with read options.
func LoadModuleWith(g *graph.Graph, unit, dir string, extra []Extra, opts ReadOptions) (Result, error) {
	installed, err := readManifest(dir)
	if err != nil {
		return Result{}, err
	}
	root, err := filepath.Abs(dir)
	if err != nil {
		return Result{}, err
	}
	cache := opts.Cache
	if cache == nil {
		cache = NewDirCache()
	}
	l := &loader{g: g, unit: unit, root: root, bounds: opts.Bounds, cache: cache, installed: installed, srcs: map[string][]byte{}}
	if opts.Only != nil {
		l.only = map[string]bool{}
		for _, f := range opts.Only {
			l.only[f] = true
		}
	}
	if err := l.module(dir, "", extra, nil); err != nil {
		return Result{}, err
	}
	return Result{Moved: l.moved, Missing: l.missing, Calls: l.calls}, nil
}

type loader struct {
	g         *graph.Graph
	root      string // the root module's directory (path.root, path.cwd)
	bounds    []string
	cache     *DirCache
	only      map[string]bool // ReadOptions.Only; nil: no filter
	unit      string
	moved     []Moved
	installed map[string]string // module key ("net.sub") -> directory, from modules.json
	missing   []string
	calls     []Call
	srcs      map[string][]byte // file name (as in ranges) -> contents, for content hashes
	// module call path -> provider name in the child ("aws", "aws.east") -> the parent's
	// configuration passed to it (module "x" { providers = { aws = aws.remote } })
	providerMaps map[string]map[string]string
}

// readManifest reads .terraform/modules/modules.json, which `terraform init` / `tofu init`
// writes: one entry per module call path with the directory it was installed to (relative
// to the root module). No manifest means nothing was installed; that is not an error.
func readManifest(root string) (map[string]string, error) {
	src, err := fsread.Read(filepath.Join(root, ".terraform", "modules", "modules.json"), fsread.MaxConfig)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var m struct {
		Modules []struct{ Key, Dir string }
	}
	if err := json.Unmarshal(src, &m); err != nil {
		return nil, fmt.Errorf("modules.json: %w", err)
	}
	out := map[string]string{}
	for _, e := range m.Modules {
		if e.Key != "" {
			out[e.Key] = filepath.Join(root, e.Dir)
		}
	}
	return out, nil
}

// manifestKey turns "module.a.module.b" into the manifest key "a.b".
func manifestKey(module string) string {
	return strings.ReplaceAll(strings.TrimPrefix(module, "module."), ".module.", ".")
}

// block is one declaration with the body its references come from.
type block struct {
	id   graph.ID
	kind graph.Kind
	body *hclsyntax.Body      // resource, data, module, provider, output
	expr hclsyntax.Expression // local (a single expression)
	pos  hcl.Range
	full hcl.Range // the whole block or attribute, for the content hash
}

func (l *loader) id(module, ref string) graph.ID {
	return graph.ID{Unit: l.unit, Module: module, Ref: ref}
}

func join(module, child string) string {
	if module == "" {
		return child
	}
	return module + "." + child
}

// HashRange is a content hash of the HCL in src at r: its tokens without comments and
// newlines, so reformatting or editing a comment is not a change. Empty if r is outside src.
func HashRange(src []byte, r hcl.Range) string {
	if r.Start.Byte < 0 || r.End.Byte > len(src) || r.Start.Byte >= r.End.Byte {
		return ""
	}
	toks, _ := hclsyntax.LexConfig(src[r.Start.Byte:r.End.Byte], r.Filename, hcl.InitialPos)
	h := sha256.New()
	for _, t := range toks {
		if t.Type == hclsyntax.TokenComment || t.Type == hclsyntax.TokenNewline || t.Type == hclsyntax.TokenEOF {
			continue
		}
		fmt.Fprintf(h, "%d:%s\x00", t.Type, t.Bytes)
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// parseDir parses every .tf file of dir plus extra; srcs receives each file's contents by
// the name used in its ranges (for content hashes).
// only, when not nil, names the files of dir that may be read.
func parseDir(dir string, extra []Extra, srcs map[string][]byte, only map[string]bool) ([]*hclsyntax.Body, []string, error) {
	var bodies []*hclsyntax.Body
	var names []string
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil, err
	}
	var files []string
	for _, e := range entries {
		// .tofu files are OpenTofu-only; a PoC limitation to revisit (they override .tf).
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".tf") && (only == nil || only[e.Name()]) {
			files = append(files, e.Name())
		}
	}
	sort.Strings(files)
	for _, f := range files {
		src, err := fsread.Read(filepath.Join(dir, f), fsread.MaxConfig)
		if err != nil {
			return nil, nil, err
		}
		srcs[filepath.Join(dir, f)] = src
		file, diags := hclsyntax.ParseConfig(src, filepath.Join(dir, f), hcl.InitialPos)
		if diags.HasErrors() {
			return nil, nil, fmt.Errorf("parse %s: %s", f, diags.Error())
		}
		bodies = append(bodies, file.Body.(*hclsyntax.Body))
		names = append(names, f)
	}
	for _, x := range extra {
		srcs[x.Name] = x.Src
		file, diags := hclsyntax.ParseConfig(x.Src, x.Name, hcl.InitialPos)
		if diags.HasErrors() {
			return nil, nil, fmt.Errorf("parse %s: %s", x.Name, diags.Error())
		}
		bodies = append(bodies, file.Body.(*hclsyntax.Body))
		names = append(names, x.Name)
	}
	return bodies, names, nil
}

func pos(r hcl.Range) string { return fmt.Sprintf("%s:%d", r.Filename, r.Start.Line) }

// UnreadConfig is the ref of a module's node standing in for its unread files.
const UnreadConfig = "unread-config"

// unreadFiles lists configuration files parseDir does not parse: JSON syntax and OpenTofu's
// .tofu files (which also override .tf files of the same name).
func unreadFiles(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var out []string
	for _, e := range entries {
		n := e.Name()
		if !e.IsDir() && (strings.HasSuffix(n, ".tf.json") || strings.HasSuffix(n, ".tofu") || strings.HasSuffix(n, ".tofu.json")) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out, nil
}

// module loads one module. call is the module call it is loaded from (nil for the root
// module, whose variables are not known here); it is used only to evaluate file paths.
func (l *loader) module(dir, module string, extra []Extra, call *callSite) error {
	var only map[string]bool
	if module == "" {
		only = l.only
	}
	bodies, _, err := parseDir(dir, extra, l.srcs, only)
	if err != nil {
		return err
	}
	unread, err := unreadFiles(dir)
	if err != nil {
		return err
	}
	var blocks []block
	var calls []*hclsyntax.Block
	var imports []*hclsyntax.Block

	// Pass 1: declare every node in this module.
	for _, body := range bodies {
		for _, b := range body.Blocks {
			switch b.Type {
			case "variable":
				blocks = append(blocks, block{id: l.id(module, "var."+b.Labels[0]), kind: graph.Variable, body: b.Body, pos: b.DefRange(), full: b.Range()})
			case "output":
				blocks = append(blocks, block{id: l.id(module, "output."+b.Labels[0]), kind: graph.Output, body: b.Body, pos: b.DefRange(), full: b.Range()})
			case "resource":
				blocks = append(blocks, block{id: l.id(module, b.Labels[0]+"."+b.Labels[1]), kind: graph.Resource, body: b.Body, pos: b.DefRange(), full: b.Range()})
			case "data":
				blocks = append(blocks, block{id: l.id(module, "data."+b.Labels[0]+"."+b.Labels[1]), kind: graph.Data, body: b.Body, pos: b.DefRange(), full: b.Range()})
			case "locals":
				for name, a := range b.Body.Attributes {
					blocks = append(blocks, block{id: l.id(module, "local."+name), kind: graph.Local, expr: a.Expr, pos: a.SrcRange, full: a.SrcRange})
				}
			case "provider":
				ref := "provider." + b.Labels[0]
				if a, ok := b.Body.Attributes["alias"]; ok {
					if v, d := a.Expr.Value(nil); !d.HasErrors() && v.Type().FriendlyName() == "string" {
						ref += "." + v.AsString()
					}
				}
				blocks = append(blocks, block{id: l.id(module, ref), kind: graph.Provider, body: b.Body, pos: b.DefRange(), full: b.Range()})
			case "module":
				blocks = append(blocks, block{id: l.id(module, "module."+b.Labels[0]), kind: graph.ModuleCall, body: b.Body, pos: b.DefRange(), full: b.Range()})
				calls = append(calls, b)
			case "moved":
				from, to := traversalText(b.Body.Attributes["from"]), traversalText(b.Body.Attributes["to"])
				if from != "" && to != "" {
					l.moved = append(l.moved, Moved{Unit: l.unit, Module: module, From: from, To: to})
				}
			case "removed":
				// The resource is gone from config but still in state: give it a node so a
				// change can be seeded on it (its planned action is forget or destroy).
				if from := traversalText(b.Body.Attributes["from"]); from != "" && !strings.HasPrefix(from, "module.") {
					kind := graph.Resource
					if strings.HasPrefix(from, "data.") {
						kind = graph.Data
					}
					blocks = append(blocks, block{id: l.id(module, from), kind: kind, body: b.Body, pos: b.DefRange(), full: b.Range()})
				}
			case "import":
				imports = append(imports, b)
				// removed, check, terraform: no nodes. check assertions do not change resources.
			}
		}
	}
	scope := l.moduleScope(dir, blocks, call)
	for _, b := range blocks {
		var body hclsyntax.Node = b.body
		if b.body == nil {
			body = b.expr
		}
		typ := strings.SplitN(b.id.Ref, ".", 2)[0]
		if b.kind == graph.Data {
			typ = "data." + strings.SplitN(strings.TrimPrefix(b.id.Ref, "data."), ".", 2)[0]
		}
		h := l.withReads(HashRange(l.srcs[b.full.Filename], b.full), scope, body, typ)
		l.g.AddNode(graph.Node{ID: b.id, Kind: b.kind, Pos: pos(b.pos), Hash: h})
	}

	// Child modules load fully before this module's edges refer to their outputs.
	opaque := map[string]bool{}
	for _, c := range calls {
		name := c.Labels[0]
		src := literal(c.Body.Attributes["source"])
		child := join(module, "module."+name)
		if obj, ok := attrExpr(c.Body.Attributes["providers"]).(*hclsyntax.ObjectConsExpr); ok {
			for _, it := range obj.Items {
				k, dk := hcl.AbsTraversalForExpr(it.KeyExpr)
				v, dv := hcl.AbsTraversalForExpr(it.ValueExpr)
				if dk.HasErrors() || dv.HasErrors() {
					continue
				}
				if l.providerMaps == nil {
					l.providerMaps = map[string]map[string]string{}
				}
				if l.providerMaps[child] == nil {
					l.providerMaps[child] = map[string]string{}
				}
				l.providerMaps[child][strings.Join(names(k), ".")] = strings.Join(names(v), ".")
			}
		}
		childDir := ""
		if strings.HasPrefix(src, "./") || strings.HasPrefix(src, "../") {
			childDir = filepath.Join(dir, src)
			if _, err := os.Stat(childDir); err != nil {
				// Broken reference (Terraform would fail too): opaque and reported, so one bad
				// call does not hide the rest of the root.
				l.missing = append(l.missing, join(module, "module."+name)+": "+src)
				l.calls = append(l.calls, Call{ID: l.id(module, "module."+name), Source: src})
				opaque[name] = true
				l.g.Widen(l.id(module, "module."+name), nil, "local module source does not exist: "+src+"; treated as one opaque node")
				continue
			}
		} else if d, ok := l.installed[manifestKey(child)]; ok {
			childDir = d // remote source installed by init
		}
		if childDir == "" {
			l.calls = append(l.calls, Call{ID: l.id(module, "module."+name), Source: src})
		} else {
			abs, err := filepath.Abs(childDir)
			if err != nil {
				return err
			}
			l.calls = append(l.calls, Call{ID: l.id(module, "module."+name), Source: src, Dir: abs})
		}
		if childDir != "" {
			if err := l.module(childDir, child, nil, newCallSite(c, scope)); err != nil {
				return fmt.Errorf("module %s: %w", name, err)
			}
		} else {
			// Remote source not installed (no init, or a stale manifest): the call becomes
			// one opaque node: inputs flow into it, outputs flow out of it.
			opaque[name] = true
			l.g.Widen(l.id(module, "module."+name), nil, "module source not on disk: "+src+"; treated as one opaque node")
		}
	}

	// Pass 2: edges.
	for _, b := range blocks {
		switch {
		case b.expr != nil:
			l.refsTo(b.id, module, b.expr, graph.Reference, opaque, nil)
		case b.kind == graph.ModuleCall:
			l.moduleCall(b, module, opaque)
		default:
			body := b.body
			if b.kind == graph.Resource || b.kind == graph.Data {
				// provider = aws.east names a provider configuration (providerEdge), not a value.
				body = withoutAttr(body, "provider")
			}
			l.bodyRefs(b.id, module, body, graph.Reference, opaque, nil)
		}
		if b.kind == graph.Resource || b.kind == graph.Data {
			l.providerEdge(b, module)
		}
	}
	for _, b := range imports {
		to := traversalText(b.Body.Attributes["to"])
		if to != "" && l.g.Has(l.id(module, to)) {
			if a, ok := b.Body.Attributes["id"]; ok {
				l.refsTo(l.id(module, to), module, a.Expr, graph.Reference, opaque, nil)
			}
		}
	}
	if len(unread) > 0 {
		// What the files declare and read is unknown: everything in the module feeds one
		// node that reaches everything in the module (child modules included). Sound, coarse.
		h := sha256.New()
		for _, f := range unread {
			src, err := fsread.Read(filepath.Join(dir, f), fsread.MaxConfig)
			if err != nil {
				return err
			}
			fmt.Fprintf(h, "%s\x00%d\x00", f, len(src))
			h.Write(src)
			l.missing = append(l.missing, prefixModule(module, f+" not read (JSON or OpenTofu syntax); one opaque node"))
		}
		at := l.id(module, UnreadConfig)
		l.g.AddNode(graph.Node{ID: at, Kind: graph.Local, Pos: filepath.Join(dir, unread[0]), Hash: fmt.Sprintf("%x", h.Sum(nil))})
		var inside []graph.ID
		for _, n := range l.g.Nodes(func(n graph.Node) bool {
			return n.ID.Unit == l.unit && n.ID != at && (n.ID.Module == module || strings.HasPrefix(n.ID.Module, join(module, "module.")))
		}) {
			if n.ID.Module == module {
				l.g.AddEdge(n.ID, at, graph.Reference)
			}
			inside = append(inside, n.ID)
		}
		l.g.Widen(at, inside, "configuration files not read (JSON or OpenTofu syntax): "+strings.Join(unread, ", "))
	}
	return nil
}

// moduleScope is the path scope of a module: its locals and, in a child module, each
// variable's value (the call's argument, else the default, else unknown).
func (l *loader) moduleScope(dir string, blocks []block, call *callSite) *pathScope {
	locals := map[string]hclsyntax.Expression{}
	var vars map[string]cty.Value
	if call != nil {
		vars = map[string]cty.Value{}
	}
	for _, b := range blocks {
		switch b.kind {
		case graph.Local:
			locals[strings.TrimPrefix(b.id.Ref, "local.")] = b.expr
		case graph.Variable:
			if call == nil {
				continue
			}
			name := strings.TrimPrefix(b.id.Ref, "var.")
			v, ok := cty.DynamicVal, false
			if x, passed := call.args[name]; passed {
				var d hcl.Diagnostics
				if v, d = x.Value(call.scope.ctx(x)); d.HasErrors() {
					v = cty.DynamicVal
				}
				ok = true
			}
			if !ok {
				v = cty.DynamicVal
				if a, has := b.body.Attributes["default"]; has {
					if d, diags := a.Expr.Value(nil); !diags.HasErrors() {
						v = d
					}
				}
			}
			vars[name] = v
		}
	}
	return l.newScope(dir, locals, vars, call)
}

// newCallSite is a module call's arguments, written in the caller's scope.
func newCallSite(c *hclsyntax.Block, scope *pathScope) *callSite {
	args := map[string]hclsyntax.Expression{}
	for name, a := range c.Body.Attributes {
		switch name {
		case "source", "version", "providers", "count", "for_each", "depends_on":
			continue
		}
		args[name] = a.Expr
	}
	return &callSite{args: args, scope: scope}
}

// prefixModule renders "module.x: msg", or "msg" for the root module.
func prefixModule(module, msg string) string {
	if module == "" {
		return msg
	}
	return module + ": " + msg
}

// moduleCall wires a module call: each argument's references flow into the child's var of
// the same name; for_each/count/depends_on flow into the call node, which is widened over
// every node inside the child (its keys or existence may change, so nothing inside is safe).
func (l *loader) moduleCall(b block, module string, opaque map[string]bool) {
	name := strings.TrimPrefix(b.id.Ref, "module.")
	child := join(module, "module."+name)
	for attr, a := range b.body.Attributes {
		switch attr {
		case "source", "version", "providers":
		case "for_each", "count":
			l.refsTo(b.id, module, a.Expr, graph.Reference, opaque, nil)
		case "depends_on":
			l.refsTo(b.id, module, a.Expr, graph.DependsOn, opaque, nil)
		default:
			if opaque[name] {
				l.refsTo(b.id, module, a.Expr, graph.ModuleInput, opaque, nil)
			} else {
				l.refsTo(l.id(child, "var."+attr), module, a.Expr, graph.ModuleInput, opaque, nil)
			}
		}
	}
	if !opaque[name] {
		var inside []graph.ID
		for _, n := range l.g.Nodes(func(n graph.Node) bool {
			return n.ID.Unit == l.unit && (n.ID.Module == child || strings.HasPrefix(n.ID.Module, child+"."))
		}) {
			inside = append(inside, n.ID)
		}
		_, fe := b.body.Attributes["for_each"]
		_, ct := b.body.Attributes["count"]
		_, dep := b.body.Attributes["depends_on"]
		if fe || ct || dep {
			l.g.Widen(b.id, inside, "module call for_each/count/depends_on: instances or ordering may change, whole module in the blast")
		}
	}
}

// bodyRefs adds edges from everything referenced anywhere in body to target. Nested blocks
// are walked (dynamic, lifecycle, provisioner...). The reason is refined per attribute.
func (l *loader) bodyRefs(target graph.ID, module string, body *hclsyntax.Body, why graph.Reason, opaque map[string]bool, scope map[string]bool) {
	for name, a := range body.Attributes {
		r := why
		switch name {
		case "depends_on":
			r = graph.DependsOn
		case "replace_triggered_by":
			r = graph.ReplaceTriggeredBy
		}
		l.refsTo(target, module, a.Expr, r, opaque, scope)
	}
	for _, nb := range body.Blocks {
		inner := scope
		if nb.Type == "dynamic" && len(nb.Labels) > 0 {
			// The iterator (the label, or `iterator = x`) is a local symbol, not a reference.
			inner = map[string]bool{}
			for k := range scope {
				inner[k] = true
			}
			it := nb.Labels[0]
			if a, ok := nb.Body.Attributes["iterator"]; ok {
				if kw := hcl.ExprAsKeyword(a.Expr); kw != "" {
					it = kw
				}
			}
			inner[it] = true
		}
		l.bodyRefs(target, module, nb.Body, why, opaque, inner)
	}
}

// refsTo adds an edge from every block expr refers to, to target.
func (l *loader) refsTo(target graph.ID, module string, expr hclsyntax.Expression, why graph.Reason, opaque map[string]bool, scope map[string]bool) {
	for _, t := range expr.Variables() {
		root := t.RootName()
		if scope[root] {
			continue
		}
		for _, dep := range l.resolve(module, t, opaque, why == graph.DependsOn) {
			l.g.AddEdge(dep, target, why)
		}
	}
}

// resolve maps a traversal to the node(s) it refers to. A whole-module reference (value or
// depends_on) means everything in the module; ordering is kept for callers' clarity.
func (l *loader) resolve(module string, t hcl.Traversal, opaque map[string]bool, ordering bool) []graph.ID {
	parts := names(t)
	switch parts[0] {
	case "each", "count", "path", "self", "terraform":
		return nil
	case "var", "local":
		if len(parts) < 2 {
			return nil
		}
		return []graph.ID{l.id(module, parts[0]+"."+parts[1])}
	case "resource":
		// Explicit form of a managed resource reference: resource.<type>.<name>.
		if len(parts) < 3 {
			return nil
		}
		return []graph.ID{l.id(module, parts[1]+"."+parts[2])}
	case "data":
		if len(parts) < 3 {
			return nil
		}
		return []graph.ID{l.id(module, "data."+parts[1]+"."+parts[2])}
	case "module":
		if len(parts) < 2 {
			return nil
		}
		call := l.id(module, "module."+parts[1])
		if opaque[parts[1]] {
			return []graph.ID{call}
		}
		child := join(module, "module."+parts[1])
		// module.x.out and module.x[k].out are output-level; module.x, module.x[k] and
		// `for ... in module.x` refer to the whole module, which in Terraform depends on every
		// resource in it (the module's close node; verified with terraform graph 1.15.8).
		if out := moduleOutput(t); out != "" {
			return []graph.ID{l.id(child, "output."+out)}
		}
		var whole []graph.ID // every resource and data source inside, plus x's own outputs
		for _, n := range l.g.Nodes(func(n graph.Node) bool {
			inside := n.ID.Unit == l.unit && (n.ID.Module == child || strings.HasPrefix(n.ID.Module, child+"."))
			return inside && (n.Kind == graph.Resource || n.Kind == graph.Data || (n.Kind == graph.Output && n.ID.Module == child))
		}) {
			whole = append(whole, n.ID)
		}
		return whole
	default:
		if len(parts) < 2 {
			return nil
		}
		return []graph.ID{l.id(module, parts[0]+"."+parts[1])}
	}
}

// providerEdge: a resource depends on its provider configuration, so a provider change
// (default_tags, assume role, region) reaches it. Child modules inherit the root's provider.
func (l *loader) providerEdge(b block, module string) {
	ref := "provider." + strings.SplitN(strings.TrimPrefix(b.id.Ref, "data."), "_", 2)[0]
	if a, ok := b.body.Attributes["provider"]; ok {
		if txt := traversalText(a); txt != "" {
			ref = "provider." + txt
		}
	}
	for m := module; ; {
		if l.g.Has(l.id(m, ref)) {
			l.g.AddEdge(l.id(m, ref), b.id, graph.ProviderConfig)
			return
		}
		if m == "" {
			return
		}
		// Leaving module m for its parent: a providers = {} map on m's call renames the
		// configuration. Without a mapping it is inherited under the same name.
		if to, ok := l.providerMaps[m][strings.TrimPrefix(ref, "provider.")]; ok {
			ref = "provider." + to
		}
		i := strings.LastIndex(m, ".module.")
		if i < 0 {
			m = ""
		} else {
			m = m[:i]
		}
	}
}

// moduleOutput returns "out" for module.x.out or module.x[k].out, "" for a whole-module
// reference (module.x, module.x[k], module.x[*], or anything not a plain output access).
func moduleOutput(t hcl.Traversal) string {
	i := 2 // after TraverseRoot "module" and TraverseAttr name
	if i < len(t) {
		if _, ok := t[i].(hcl.TraverseIndex); ok {
			i++
		}
	}
	if i < len(t) {
		if a, ok := t[i].(hcl.TraverseAttr); ok {
			return a.Name
		}
	}
	return ""
}

func names(t hcl.Traversal) []string {
	var out []string
	for _, step := range t {
		switch s := step.(type) {
		case hcl.TraverseRoot:
			out = append(out, s.Name)
		case hcl.TraverseAttr:
			out = append(out, s.Name)
		default:
			return out // an index: stop, the address prefix is what identifies the block
		}
	}
	return out
}

// traversalText renders a static traversal attribute (moved from/to, import to, provider =
// aws.alias) as text without index keys.
func attrExpr(a *hclsyntax.Attribute) hclsyntax.Expression {
	if a == nil {
		return nil
	}
	return a.Expr
}

func traversalText(a *hclsyntax.Attribute) string {
	if a == nil {
		return ""
	}
	t, diags := hcl.AbsTraversalForExpr(a.Expr)
	if diags.HasErrors() {
		return ""
	}
	return strings.Join(names(t), ".")
}

func literal(a *hclsyntax.Attribute) string {
	if a == nil {
		return ""
	}
	v, diags := a.Expr.Value(nil)
	if diags.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type().FriendlyName() != "string" {
		return ""
	}
	return v.AsString()
}

// withoutAttr is body minus one top-level attribute (a shallow copy).
func withoutAttr(body *hclsyntax.Body, name string) *hclsyntax.Body {
	if _, ok := body.Attributes[name]; !ok {
		return body
	}
	c := *body
	c.Attributes = hclsyntax.Attributes{}
	for k, a := range body.Attributes {
		if k != name {
			c.Attributes[k] = a
		}
	}
	return &c
}
