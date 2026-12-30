// Package tgread is an adapter: it discovers Terragrunt units under a live directory, loads
// each unit's Terraform module through hclread, and adds the edges between units that
// Terragrunt creates: dependency.<name>.outputs.<out> in `inputs` (directly or through
// Terragrunt locals, exposed includes or files read with read_terragrunt_config) flows into the
// downstream unit's var.<input>.
//
// It reads terragrunt.hcl statically with hcl/v2, because `terragrunt render --json` resolves
// inputs to values and loses which dependency output fed which input.
// It does not run Terragrunt.
//
// Paths (include, terraform.source, dependency config_path, read_terragrunt_config) are
// evaluated statically (eval.go). Remote sources resolve through Options.SourceMap. Stack
// files are in stack.go.
//
// Soundness rules: nothing that cannot be resolved is dropped silently. A unit whose
// configuration cannot be read is reported in Result.Failed and becomes one "unreadable" node
// that its dependents still reach. A reference that cannot be resolved is recorded as
// unresolved in the graph. An `inputs` that is not an object literal sends every reference in
// it to every root variable of the unit.
package tgread

import (
	"fmt"
	"math/big"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/convert"

	"github.com/kevin-burns/tgreach/internal/graph"
	"github.com/kevin-burns/tgreach/internal/hclread"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

// Result describes what was loaded.
type Result struct {
	Units   []string // units read, including failed ones
	Moved   []hclread.Moved
	Failed  []Failure
	Missing []string // "unit: module.x: ../src" local module sources that do not exist (opaque)
	// Warnings: configuration tgreach reads but Terragrunt rejects (see Warning).
	Warnings []Warning
	// Calls: every module call read, in every readable unit.
	Calls []hclread.Call
	// Sources: unit -> its Terraform module source. Units whose dependencies could not be
	// read have no entry.
	Sources map[string]UnitSource
	// StackMembers: stack name -> key (unit or nested stack label) -> the units behind it, for
	// dependency blocks that target a stack directory.
	StackMembers map[string]map[string][]string
}

// UnitSource is where a unit's Terraform module comes from.
type UnitSource struct {
	Source string // terraform.source as Terragrunt evaluates it; "" when the unit sets none
	Dir    string // the module directory; "" when the source did not resolve to one
	Note   string // what resolving the source did not check, e.g. a registry version; "" when nothing
}

// Failure is a unit (or stack) that could not be read. Its blast is unknown.
type Failure struct {
	Unit      string
	Err       error
	fromStack bool // reported while reading a stack file
	// salvaged: the unit's dependency blocks were still read (its module, terraform.source or
	// generated Terraform is what failed). nil: its dependencies are unknown.
	salvaged *unit
}

// DepsKnown reports whether the unit's dependency blocks were still read: only its module,
// terraform.source or generated Terraform failed.
func (f Failure) DepsKnown() bool { return f.salvaged != nil }

// Options configure loading.
type Options struct {
	// SourceMap maps a remote repository ("github.com/acme/catalog") to a local clone, like
	// Terragrunt's --source-map. Applies to unit.source in stack files and terraform.source.
	SourceMap map[string]string
	// Checkout reports what the git checkout at dir holds. With it, a registry source (tfr://)
	// with no --source-map entry is read from the copy Terragrunt downloaded into the unit's
	// .terragrunt-cache. nil: registry sources need --source-map.
	Checkout func(dir string) (Checkout, error)

	fs     fsView    // generated stack directories -> their source directories (set by readStack)
	values cty.Value // the stack values of the unit being read (set by readStack)
	// autoinclude bodies belong to the stack file: evaluated in its scope, locals are its locals
	preScope *evalScope
	preStack *stack
	// lenient: read only what decides the unit's dependencies. terraform.source and generate
	// errors are ignored; includes, locals and dependency paths must still evaluate.
	lenient bool
}

// file is one configuration file merged into a unit, or read by it.
type file struct {
	body     *hclsyntax.Body
	scope    evalScope
	deps     map[string]string // dependency label -> unit name, declared in this file ("x[key]" if expanded)
	expanded map[string]bool   // labels with an expansion block
	stack    *stack            // set for an autoinclude body: its local.x are the stack's locals
	warnings []Warning         // found while reading its blocks (see lintUnit)
}

type unit struct {
	name       string
	dir        string
	files      []*file          // autoinclude, terragrunt.hcl, then included files: first wins
	includes   map[string]*file // include label -> file, for include.NAME.*
	reads      map[string]*file // local name -> file read with read_terragrunt_config(...)
	source     string           // resolved local module dir ("" when terraform.source did not resolve)
	sourceText string           // terraform.source as evaluated ("" when the unit has none)
	sourceOnly []string         // the files of source to read (nil: all), for a downloaded registry module
	sourceNote string           // what resolving the source did not check ("" when nothing)
	sourceExpr hclsyntax.Expression
	sourceAt   *hcl.Range           // terraform.source attribute, when set: its hash covers ?ref= bumps
	depBlocks  map[string]hcl.Range // dependency label -> block (its hash covers config_path edits)
	skipOut    map[string]bool      // dependency label -> skip_outputs = true (ordering only)
	orderOnly  []string             // units from dependencies { paths } (ordering only)
	extra      []hclread.Extra
	deps       map[string]string               // dependency label -> unit name (all files); an expanded dependency is "label[key]" per instance
	expanded   map[string]bool                 // dependency labels with an expansion block (possibly zero instances)
	values     map[string]hclsyntax.Expression // stack unit values, evaluated in the stack
	stack      *stack                          // the stack file that generates this unit, if any
	valuesFrom *stack                          // where values are written: the parent stack for a unit a stack-level autoinclude adds; nil = stack
	generated  []generated
}

// generated is a generate block whose contents carry unknown values.
type generated struct {
	file string // name the generated file is parsed under (node positions start with it)
	expr hclsyntax.Expression
}

// Unreadable is the ref of the node standing in for a unit that could not be read.
const Unreadable = "unit.unreadable"

// Load discovers every unit under live and builds the graph.
func Load(g *graph.Graph, live string) (Result, error) { return LoadWith(g, live, Options{}) }

// LoadWith is Load with options. It returns an error only when nothing sensible can be
// loaded; individual units that fail are in Result.Failed.
func LoadWith(g *graph.Graph, live string, opts Options) (Result, error) {
	live, err := filepath.Abs(live)
	if err != nil {
		return Result{}, err
	}
	sm := map[string]string{}
	for k, v := range opts.SourceMap {
		key, ok := registryKey(k)
		if !ok {
			key = normRepo(k)
		}
		if sm[key], err = filepath.Abs(v); err != nil {
			return Result{}, err
		}
	}
	opts.SourceMap = sm
	var res Result
	units, stacks, failed, err := discover(live, opts)
	if err != nil {
		return Result{}, err
	}
	res.Failed = failed
	for _, u := range units {
		res.Warnings = append(res.Warnings, lintUnit(live, u)...)
	}
	// Pass 1: every unit's Terraform, so cross-unit edges can find the outputs.
	var ok []*unit
	// A file read with an unknown path (file(var.x)) may be anywhere in the live tree.
	reads := hclread.ReadOptions{Bounds: []string{live}, Cache: hclread.NewDirCache()}
	for _, u := range units {
		reads := reads
		reads.Only = u.sourceOnly
		r, err := hclread.LoadModuleWith(g, u.name, u.source, u.extra, reads)
		if err != nil {
			res.Failed = append(res.Failed, Failure{Unit: u.name, Err: fmt.Errorf("module %s: %w", u.source, err), salvaged: u})
			continue
		}
		res.Moved = append(res.Moved, r.Moved...)
		res.Calls = append(res.Calls, r.Calls...)
		for _, m := range r.Missing {
			res.Missing = append(res.Missing, u.name+": "+m)
		}
		ok = append(ok, u)
	}
	byName := map[string]*stack{}
	for _, s := range stacks {
		byName[s.name] = s
	}
	failedUnits := map[string]bool{}
	for _, f := range res.Failed {
		failedUnits[f.Unit] = true
		g.MarkUnitUnreadable(f.Unit, f.salvaged != nil)
		if f.salvaged != nil {
			// Nothing about how it uses its dependencies is known: every one is ordering-only.
			addUnitDeps(g, f.salvaged, byName, func(string) bool { return true }, true)
		}
		g.AddNode(graph.Node{ID: graph.ID{Unit: f.Unit, Ref: Unreadable}, Kind: graph.Resource, Pos: f.Err.Error()})
		g.Widen(graph.ID{Unit: f.Unit, Ref: Unreadable}, nil, "unit could not be read: "+f.Err.Error())
	}
	// Pass 2: stack locals and values, then Terragrunt locals, values and inputs.
	srcs := &sources{files: map[string][]byte{}}
	for _, s := range stacks {
		wireStack(g, s, srcs)
	}
	for _, u := range ok {
		wireUnit(g, u, failedUnits, byName, srcs)
	}
	res.StackMembers = map[string]map[string][]string{}
	var under func(s *stack) []string
	under = func(s *stack) []string {
		var all []string
		for _, u := range s.units {
			all = append(all, u)
		}
		for _, c := range s.children {
			all = append(all, under(c)...)
		}
		return all
	}
	for _, s := range stacks {
		m := map[string][]string{}
		for l, u := range s.units {
			m[l] = []string{u}
		}
		for l, c := range s.children {
			m[l] = under(c)
		}
		for kl, insts := range s.expanded { // the block label of an expanded block: every instance
			l := kl[strings.Index(kl, ".")+1:]
			m[l] = nil
			for _, i := range insts {
				m[l] = append(m[l], m[i]...)
			}
		}
		res.StackMembers[s.name] = m
	}
	res.Sources = map[string]UnitSource{}
	for _, u := range ok {
		res.Units = append(res.Units, u.name)
		res.Sources[u.name] = UnitSource{Source: u.sourceText, Dir: u.source, Note: u.sourceNote}
	}
	for _, f := range res.Failed {
		if f.salvaged != nil {
			res.Sources[f.Unit] = UnitSource{Source: f.salvaged.sourceText, Dir: f.salvaged.source, Note: f.salvaged.sourceNote}
		}
	}
	for _, f := range res.Failed {
		res.Units = append(res.Units, f.Unit)
	}
	sort.Strings(res.Units)
	return res, nil
}

// LoadRoot reads a single Terraform root module as the one unit "root".
// It is read by its absolute path, as a live tree is: positions do not depend on the
// working directory.
func LoadRoot(g *graph.Graph, dir string) (Result, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return Result{}, err
	}
	r, err := hclread.LoadModule(g, "root", abs, nil)
	res := Result{Units: []string{"root"}, Moved: r.Moved, Calls: r.Calls, Sources: map[string]UnitSource{"root": {Dir: abs}}}
	for _, m := range r.Missing {
		res.Missing = append(res.Missing, "root: "+m)
	}
	return res, err
}

func discover(live string, opts Options) ([]*unit, []*stack, []Failure, error) {
	var units []*unit
	var stacks []*stack
	var failed []Failure
	type stackRead struct {
		stacks []*stack
		units  []*unit
		failed []Failure
	}
	var reads []stackRead
	err := filepath.WalkDir(live, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// .terragrunt-stack holds what `stack generate` wrote; we read the stack file instead.
		if d.IsDir() && (d.Name() == ".terragrunt-cache" || d.Name() == ".terraform" || d.Name() == ".terragrunt-stack") {
			return filepath.SkipDir
		}
		dir := filepath.Dir(p)
		rel, _ := filepath.Rel(live, dir)
		switch d.Name() {
		case "terragrunt.hcl":
			u, err := readUnit(live, dir, dir, nil, nil, opts)
			if err != nil {
				f := Failure{Unit: filepath.ToSlash(rel), Err: err}
				lenient := opts
				lenient.lenient = true
				f.salvaged, _ = readUnit(live, dir, dir, nil, nil, lenient)
				failed = append(failed, f)
				return nil
			}
			units = append(units, u)
		case "terragrunt.stack.hcl":
			ss, us, fs := readStack(live, dir, dir, nil, nil, cty.NilVal, nil, opts)
			reads = append(reads, stackRead{ss, us, fs})
		}
		return nil
	})
	// A stack file on disk that is the generated copy of a nested stack (stack generate with
	// no_dot_terragrunt_stack, or a committed generation) was already read from its parent.
	nested := map[string]bool{}
	for _, r := range reads {
		for _, s := range r.stacks {
			if s.parent != nil {
				nested[s.name] = true
			}
		}
	}
	for _, r := range reads {
		if len(r.stacks) > 0 && nested[r.stacks[0].name] {
			continue
		}
		if len(r.stacks) == 0 && len(r.failed) == 1 && nested[r.failed[0].Unit] {
			continue
		}
		stacks = append(stacks, r.stacks...)
		units = append(units, r.units...)
		failed = append(failed, r.failed...)
	}
	// A stack unit generated beside its stack file (no_dot_terragrunt_stack), or committed after
	// `stack generate`, is also a plain terragrunt.hcl on disk: the stack reading wins.
	fromStack := map[string]bool{}
	for _, u := range units {
		if u.stack != nil {
			fromStack[u.name] = true
		}
	}
	for _, f := range failed {
		if f.fromStack {
			fromStack[f.Unit] = true
		}
	}
	var keepFailed []Failure
	for _, f := range failed {
		if f.fromStack || !fromStack[f.Unit] {
			keepFailed = append(keepFailed, f)
		}
	}
	failed = keepFailed
	var keep []*unit
	for _, u := range units {
		if u.stack != nil || !fromStack[u.name] {
			keep = append(keep, u)
		}
	}
	units = keep
	sort.Slice(units, func(i, j int) bool { return units[i].name < units[j].name })
	return units, stacks, failed, err
}

func parse(path string) (*hclsyntax.Body, error) {
	src, err := fsread.Read(path, fsread.MaxConfig)
	if err != nil {
		return nil, err
	}
	f, diags := hclsyntax.ParseConfig(src, path, hcl.InitialPos)
	if diags.HasErrors() {
		return nil, fmt.Errorf("%s", diags.Error())
	}
	return f.Body.(*hclsyntax.Body), nil
}

// newFile evaluates a file's static locals in its scope.
func newFile(body *hclsyntax.Body, s evalScope) *file {
	s.locals = fileLocals(body, s)
	return &file{body: body, scope: s, deps: map[string]string{}}
}

// readUnit reads the unit that lives (or, for a stack unit, will be generated) at dir.
// tmpl is the directory holding its terragrunt.hcl: dir itself, or a stack unit's source.
// pre are files merged ahead of it (a stack unit's autoinclude); siblings maps a stack's
// unit labels to unit names for unit.<name>.path.
func readUnit(live, dir, tmpl string, pre []*hclsyntax.Body, siblings map[string]string, opts Options) (*unit, error) {
	name, _ := filepath.Rel(live, dir)
	u := &unit{name: filepath.ToSlash(name), dir: dir, source: tmpl, deps: map[string]string{},
		includes: map[string]*file{}, reads: map[string]*file{}}
	body, err := parse(filepath.Join(tmpl, "terragrunt.hcl"))
	if err != nil {
		return nil, err
	}
	fs := opts.fs.with(dir, tmpl) // the generated unit directory is a copy of its source
	own := evalScope{fs: fs, unitDir: dir, tgDir: dir, fileDir: tmpl, values: opts.values}
	for _, b := range pre {
		if opts.preScope != nil {
			f := &file{body: b, scope: *opts.preScope, deps: map[string]string{}, stack: opts.preStack}
			u.files = append(u.files, f)
		} else {
			u.files = append(u.files, newFile(b, own))
		}
	}
	main := newFile(body, own)
	u.files = append(u.files, main)
	includeDirs := map[string]string{}
	for _, b := range body.Blocks {
		if b.Type != "include" {
			continue
		}
		a := b.Body.Attributes["path"]
		if a == nil {
			return nil, fmt.Errorf("include without path")
		}
		p, err := main.scope.evalString(a.Expr)
		if err != nil {
			return nil, fmt.Errorf("include path: %w", err)
		}
		p = main.scope.abs(p)
		inc, err := parse(fs.real(p))
		if err != nil {
			return nil, fmt.Errorf("include: %w", err)
		}
		f := newFile(inc, evalScope{fs: fs, unitDir: dir, tgDir: dir, fileDir: filepath.Dir(fs.real(p)), values: opts.values, included: true})
		label := ""
		if len(b.Labels) == 1 {
			label = b.Labels[0]
		}
		includeDirs[label] = filepath.Dir(p)
		u.files = append(u.files, f)
		if len(b.Labels) == 1 {
			u.includes[b.Labels[0]] = f
		}
	}
	// Locals and paths of the unit's own files may read include.NAME.locals (Terragrunt allows
	// local, include, feature and values in locals): re-evaluate them now that includes exist.
	if len(includeDirs) > 0 {
		for _, f := range u.files {
			if _, isInclude := includeLabel(u, f); !isInclude && f.stack == nil && !f.scope.included {
				f.scope.includeDirs = includeDirs
				f.scope.locals = fileLocals(f.body, f.scope)
			}
		}
	}
	if len(u.includes) > 0 {
		incs := map[string]cty.Value{}
		for label, f := range u.includes {
			incs[label] = cty.ObjectVal(map[string]cty.Value{"locals": cty.ObjectVal(f.scope.locals)})
		}
		iv := cty.ObjectVal(incs)
		for _, f := range u.files {
			if _, isInclude := includeLabel(u, f); isInclude || f.stack != nil {
				continue
			}
			f.scope.include = iv
			f.scope.locals = fileLocals(f.body, f.scope)
		}
	}
	for _, f := range u.files {
		if err := u.readFileBlocks(live, f, tmpl, siblings, opts); err != nil {
			return nil, err
		}
		// Locals that read another file: its dependency blocks and inputs can carry
		// dependency outputs (local.x.dependency.vpc.outputs.id).
		for _, b := range f.body.Blocks {
			if b.Type != "locals" {
				continue
			}
			for k, a := range b.Body.Attributes {
				fc, ok := a.Expr.(*hclsyntax.FunctionCallExpr)
				if !ok || fc.Name != "read_terragrunt_config" || len(fc.Args) == 0 {
					continue
				}
				p, err := f.scope.evalString(fc.Args[0])
				if err != nil {
					return nil, fmt.Errorf("local %s: read_terragrunt_config path: %w", k, err)
				}
				p = f.scope.abs(p)
				rb, err := parse(fs.real(p))
				if err != nil {
					if len(fc.Args) > 1 && os.IsNotExist(err) {
						continue // default value used; it is a literal or a local
					}
					return nil, fmt.Errorf("local %s: %w", k, err)
				}
				rf := newFile(rb, evalScope{fs: fs, unitDir: dir, tgDir: filepath.Dir(p), fileDir: filepath.Dir(fs.real(p))})
				for _, rbk := range rb.Blocks {
					if rbk.Type == "dependency" && len(rbk.Labels) == 1 {
						if err := rf.addDependency(live, rbk, filepath.Dir(p), nil); err != nil {
							return nil, fmt.Errorf("local %s: %w", k, err)
						}
					}
				}
				u.reads[k] = rf
			}
		}
	}
	return u, nil
}

// readFileBlocks reads terraform, dependency and generate blocks of one merged file.
func (u *unit) readFileBlocks(live string, f *file, tmpl string, siblings map[string]string, opts Options) error {
	for _, b := range f.body.Blocks {
		switch b.Type {
		case "terraform":
			a := b.Body.Attributes["source"]
			if a == nil {
				continue
			}
			src, err := f.scope.evalString(a.Expr)
			if err != nil {
				if src = sourceText(a.Expr); src == "" {
					if opts.lenient {
						continue
					}
					return fmt.Errorf("terraform.source: %w", err)
				}
			}
			u.sourceText = src
			ms, err := resolveSource(u.dir, src, opts, f.scope.fs)
			u.source, u.sourceOnly, u.sourceNote = ms.dir, ms.only, ms.note // "" on error: no module dir
			if err != nil {
				if opts.lenient {
					continue
				}
				return err
			}
			if hasNonPathRefs(a.Expr) {
				u.sourceExpr = a.Expr // e.g. ?ref=${values.version}: the whole unit may change
			}
			r := a.SrcRange
			u.sourceAt = &r
		case "dependency":
			if len(b.Labels) != 1 {
				continue
			}
			// A label declared twice: references use the last block (Terragrunt 1.2.3 warns).
			// The shadowed unit stays a dependency, ordering-only: Terragrunt's DAG keeps it
			// in some layouts and tgreach cannot rule it out.
			shadowed, redeclared := u.deps[b.Labels[0]]
			if err := f.addDependency(live, b, u.dir, siblings); err != nil {
				return err
			}
			if redeclared {
				u.orderOnly = append(u.orderOnly, shadowed)
				delete(u.skipOut, b.Labels[0])
			}
			if f.expanded[b.Labels[0]] {
				if u.expanded == nil {
					u.expanded = map[string]bool{}
				}
				u.expanded[b.Labels[0]] = true
				for k, d := range f.deps {
					if depBase(k) == b.Labels[0] && k != b.Labels[0] {
						u.deps[k] = d
					}
				}
			}
			if d, ok := f.deps[b.Labels[0]]; ok || f.expanded[b.Labels[0]] {
				if ok {
					u.deps[b.Labels[0]] = d
				}
				if u.depBlocks == nil {
					u.depBlocks = map[string]hcl.Range{}
				}
				u.depBlocks[b.Labels[0]] = b.Range()
				if a := b.Body.Attributes["skip_outputs"]; a != nil {
					if v, d := a.Expr.Value(f.scope.ctx()); !d.HasErrors() && v.IsKnown() && v.Type() == cty.Bool && v.True() {
						if u.skipOut == nil {
							u.skipOut = map[string]bool{}
						}
						u.skipOut[b.Labels[0]] = true
					}
				}
			}
		case "dependencies":
			a := b.Body.Attributes["paths"]
			if a == nil {
				continue
			}
			v, d := a.Expr.Value(f.scope.ctx())
			if d.HasErrors() || !v.IsWhollyKnown() || (!v.Type().IsListType() && !v.Type().IsTupleType()) {
				return fmt.Errorf("dependencies.paths: not static")
			}
			for it := v.ElementIterator(); it.Next(); {
				_, e := it.Element()
				if e.Type() != cty.String {
					return fmt.Errorf("dependencies.paths: not a list of strings")
				}
				p := e.AsString()
				if !filepath.IsAbs(p) {
					p = filepath.Join(u.dir, p)
				}
				rel, _ := filepath.Rel(live, filepath.Clean(p))
				u.orderOnly = append(u.orderOnly, filepath.ToSlash(rel))
			}
		case "generate":
			pa, ca := b.Body.Attributes["path"], b.Body.Attributes["contents"]
			if pa == nil || ca == nil {
				continue
			}
			p, err := f.scope.evalString(pa.Expr)
			if err != nil {
				if opts.lenient {
					continue
				}
				return fmt.Errorf("generate %v: path: %w", b.Labels, err)
			}
			if !strings.HasSuffix(p, ".tf") && !strings.HasSuffix(p, ".tofu") {
				continue // backend.hcl, scripts...: not Terraform configuration
			}
			name := filepath.Join(u.dir, "(generated)", p)
			contents, err := f.scope.evalString(ca.Expr)
			if err != nil {
				// Unknown values (dependency outputs...) inside generated Terraform: read its
				// structure with placeholders, and wire those references into what it declares.
				var replaced []hcl.Traversal
				contents, replaced, err = f.scope.evalWithPlaceholders(ca.Expr)
				if err != nil {
					if opts.lenient {
						continue
					}
					// Generated Terraform we cannot see may declare anything: the unit is unknown.
					return fmt.Errorf("generate %v: contents: %w", b.Labels, err)
				}
				if len(replaced) > 0 {
					u.generated = append(u.generated, generated{file: name, expr: ca.Expr})
				}
			}
			u.extra = append(u.extra, hclread.Extra{Name: name, Src: []byte(contents)})
		}
	}
	return nil
}

// addDependency resolves a dependency block's config_path relative to base.
func (f *file) addDependency(live string, b *hclsyntax.Block, base string, siblings map[string]string) error {
	for _, nb := range b.Body.Blocks {
		if nb.Type == "expansion" {
			return f.addExpandedDependency(live, b, nb, base)
		}
	}
	if en, ok := b.Body.Attributes["enabled"]; ok {
		// Statically disabled: Terragrunt ignores the block. Unknown: keep it (sound).
		if v, d := en.Expr.Value(f.scope.ctx()); !d.HasErrors() && v.IsKnown() && v.Type() == cty.Bool && v.False() {
			return nil
		}
	}
	a := b.Body.Attributes["config_path"]
	if a == nil {
		return fmt.Errorf("dependency %q: no config_path", b.Labels[0])
	}
	if p := unitPathRef(a); p != "" {
		if siblings[p] == "" {
			return fmt.Errorf("dependency %q: unit.%s.path names no unit of this stack", b.Labels[0], p)
		}
		f.deps[b.Labels[0]] = siblings[p]
		return nil
	}
	cp, err := f.scope.evalString(a.Expr)
	if err != nil {
		return fmt.Errorf("dependency %q: config_path: %w", b.Labels[0], err)
	}
	if !filepath.IsAbs(cp) {
		cp = filepath.Join(base, cp)
	}
	rel, _ := filepath.Rel(live, filepath.Clean(cp))
	f.deps[b.Labels[0]] = filepath.ToSlash(rel)
	// A stack unit's siblings are generated directories that need not exist yet.
	if siblings == nil && !f.scope.fs.exists(cp) {
		f.warnings = append(f.warnings, Warning{Pos: posText(live, a.Expr.Range()),
			Msg: fmt.Sprintf("dependency %q: config_path %s does not exist (Terragrunt fails)", b.Labels[0], filepath.ToSlash(rel))})
	}
	return nil
}

// addExpandedDependency reads dependency "x" { expansion { for_each | count } }: one dependency
// per element, stored as "x[key]" (count: "x[0]", ...). for_each and every config_path must
// evaluate statically; otherwise the unit is unreadable.
func (f *file) addExpandedDependency(live string, b, exp *hclsyntax.Block, base string) error {
	label := b.Labels[0]
	a := b.Body.Attributes["config_path"]
	if a == nil {
		return fmt.Errorf("dependency %q: no config_path", label)
	}
	ctx := f.scope.ctx()
	insts, err := expansionInstances(exp, ctx, "dependency "+fmt.Sprintf("%q", label))
	if err != nil {
		return err
	}
	if f.expanded == nil {
		f.expanded = map[string]bool{}
	}
	f.expanded[label] = true
	for _, in := range insts {
		c := ctx.NewChild()
		c.Variables = in.vars
		v, d := a.Expr.Value(c)
		if d.HasErrors() || !v.IsKnown() || v.IsNull() || v.Type() != cty.String {
			return fmt.Errorf("dependency %q[%s]: config_path is not a static string", label, in.key)
		}
		cp := v.AsString()
		if !filepath.IsAbs(cp) {
			cp = filepath.Join(base, cp)
		}
		rel, _ := filepath.Rel(live, filepath.Clean(cp))
		f.deps[label+"["+in.key+"]"] = filepath.ToSlash(rel)
	}
	return nil
}

// instance is one element of an expansion block: its key ("web", or "0" for count) and the
// variables the block body reads (each.key/each.value, or count.index).
type instance struct {
	key  string
	vars map[string]cty.Value
}

// expansionInstances evaluates expansion { for_each | count } (Terragrunt docs,
// hcl/blocks/expansion): for_each over a set, map or object, keys strings or numbers (a number
// key is its string); count a whole number. Both must be known when the config is parsed.
func expansionInstances(exp *hclsyntax.Block, ctx *hcl.EvalContext, what string) ([]instance, error) {
	var insts []instance
	if fe, ok := exp.Body.Attributes["for_each"]; ok {
		v, d := fe.Expr.Value(ctx)
		if d.HasErrors() || !v.IsWhollyKnown() || v.IsNull() || !v.CanIterateElements() || v.Type().IsListType() || v.Type().IsTupleType() {
			return nil, fmt.Errorf("%s: expansion for_each is not a static set, map or object", what)
		}
		for it := v.ElementIterator(); it.Next(); {
			k, val := it.Element()
			if v.Type().IsSetType() {
				k = val
			}
			ks, err := convert.Convert(k, cty.String)
			if err != nil || (k.Type() != cty.String && k.Type() != cty.Number) {
				return nil, fmt.Errorf("%s: expansion for_each key is not a string or number", what)
			}
			insts = append(insts, instance{ks.AsString(), map[string]cty.Value{"each": cty.ObjectVal(map[string]cty.Value{"key": ks, "value": val})}})
		}
		return insts, nil
	}
	if ct, ok := exp.Body.Attributes["count"]; ok {
		v, d := ct.Expr.Value(ctx)
		if d.HasErrors() || !v.IsWhollyKnown() || v.IsNull() || v.Type() != cty.Number {
			return nil, fmt.Errorf("%s: expansion count is not static", what)
		}
		i, acc := v.AsBigFloat().Int64()
		if acc != big.Exact || i < 0 || i > 1000000 {
			return nil, fmt.Errorf("%s: expansion count is not a whole number from 0 to 1000000", what)
		}
		for n := int64(0); n < i; n++ {
			insts = append(insts, instance{fmt.Sprint(n), map[string]cty.Value{"count": cty.ObjectVal(map[string]cty.Value{"index": cty.NumberIntVal(n)})}})
		}
		return insts, nil
	}
	return nil, fmt.Errorf("%s: expansion without for_each or count", what)
}

// instanceDep: the unit behind dependency.x["k"] when x is expanded and k is one of its keys.
func instanceDep(deps map[string]string, parts []string) (string, bool) {
	if len(parts) < 3 {
		return "", false
	}
	d, ok := deps[parts[1]+"["+parts[2]+"]"]
	return d, ok
}

// depBase is a dependency label without an expansion key: "x[a]" -> "x".
func depBase(label string) string {
	if i := strings.Index(label, "["); i > 0 {
		return label[:i]
	}
	return label
}

// hasNonPathRefs: a source whose references are only path functions/locals evaluates to one
// fixed module; values.x or a dependency picks a revision and may change everything.
func hasNonPathRefs(expr hclsyntax.Expression) bool {
	for _, t := range expr.Variables() {
		if t.RootName() != "local" {
			return true
		}
	}
	return false
}

// resolveSource maps a source to a directory on disk. Local: "../..//live/network" means copy
// ../.. and use live/network, which on disk is the joined path. Remote: the repository part
// (before "//") must be in opts.SourceMap; the subdirectory is joined to the clone. Any query
// (?ref=) is dropped: the clone is whatever revision is checked out.
//
// dir is the directory Terragrunt resolves a relative path against: the GENERATED directory
// for a stack unit or nested stack, not the catalog it was copied from (Terragrunt docs,
// hcl/blocks/stack: "A relative source in the nested stack file resolves against
// .terragrunt-stack/dev"; the same for terraform.source, checked on 1.2.3). fs maps a path
// inside a generated directory back to the source directory it copies.
func resolveSource(dir, src string, opts Options, fs fsView) (moduleSource, error) {
	if a, ok, err := parseRegistry(src); ok {
		if err != nil {
			return moduleSource{}, err
		}
		d, only, note, err := resolveRegistry(dir, src, a, opts)
		return moduleSource{dir: d, only: only, note: note}, err
	}
	s := strings.TrimPrefix(src, "git::")
	if i := strings.Index(s, "?"); i >= 0 {
		s = s[:i]
	}
	if strings.HasPrefix(s, "./") || strings.HasPrefix(s, "../") || s == "." || filepath.IsAbs(s) {
		if !filepath.IsAbs(s) {
			s = filepath.Join(dir, s)
		}
		return moduleSource{dir: fs.real(filepath.Clean(strings.Replace(s, "//", "/", 1)))}, nil
	}
	if strings.HasPrefix(s, "cas::") {
		return moduleSource{}, fmt.Errorf("source %q is a Terragrunt CAS reference; read the stack file, not .terragrunt-stack", src)
	}
	repo, sub := splitRemote(s)
	if local, ok := opts.SourceMap[normRepo(repo)]; ok {
		return moduleSource{dir: filepath.Join(local, sub)}, nil
	}
	return moduleSource{}, fmt.Errorf("remote source %q: map %q to a local clone with --source-map", src, normRepo(repo))
}

// moduleSource is where a source resolved to.
type moduleSource struct {
	dir  string
	only []string // the configuration files of dir to read; nil: all of them
	note string   // what was not checked on the way, "" when nothing
}

// splitRemote splits "github.com/acme/catalog//units/db" at the "//" that follows the
// repository (not the one in a URL scheme).
func splitRemote(s string) (repo, sub string) {
	body := s
	scheme := ""
	if i := strings.Index(s, "://"); i >= 0 {
		scheme, body = s[:i+3], s[i+3:]
	}
	if i := strings.Index(body, "//"); i >= 0 {
		return scheme + body[:i], body[i+2:]
	}
	return s, ""
}

// normRepo makes "git::https://github.com/acme/catalog.git", "github.com/acme/catalog",
// "git@github.com:acme/catalog.git" and "ssh://git@github.com/acme/catalog" the same key.
func normRepo(r string) string {
	r = strings.TrimPrefix(r, "git::")
	scheme := false
	if i := strings.Index(r, "://"); i >= 0 {
		r, scheme = r[i+3:], true
	}
	host := r
	if i := strings.IndexAny(r, "/:"); i >= 0 {
		host = r[:i]
	}
	if i := strings.LastIndex(host, "@"); i >= 0 { // user@ (git@github.com)
		r, host = r[i+1:], host[i+1:]
	}
	if !scheme && strings.HasPrefix(r, host+":") { // scp-like host:owner/repo
		r = host + "/" + r[len(host)+1:]
	}
	// Host names ignore case; so do GitHub owner and repository names. Other servers may
	// not, so their paths keep their case.
	r = strings.ToLower(host) + r[len(host):]
	if strings.HasPrefix(r, "github.com/") {
		r = strings.ToLower(r)
	}
	return strings.TrimSuffix(strings.TrimSuffix(r, "/"), ".git")
}

// sourceText returns a source string; for a template such as
// "github.com/acme/catalog//modules/app?ref=${values.version}" it returns the static prefix
// when that prefix already reaches the query (the interpolation only picks a revision).
func sourceText(expr hclsyntax.Expression) string {
	if v, d := expr.Value(nil); !d.HasErrors() && v.IsKnown() && !v.IsNull() && v.Type().FriendlyName() == "string" {
		return v.AsString()
	}
	t, ok := expr.(*hclsyntax.TemplateExpr)
	if !ok {
		return ""
	}
	var b strings.Builder
	for _, p := range t.Parts {
		lit, ok := p.(*hclsyntax.LiteralValueExpr)
		if !ok {
			break
		}
		b.WriteString(lit.Val.AsString())
	}
	if strings.Contains(b.String(), "?") {
		return b.String()
	}
	return ""
}

// unitPathRef returns X for config_path = unit.X.path.
func unitPathRef(a *hclsyntax.Attribute) string {
	if a == nil {
		return ""
	}
	t, d := hcl.AbsTraversalForExpr(a.Expr)
	if d.HasErrors() || len(t) != 3 || t.RootName() != "unit" {
		return ""
	}
	x, ok1 := t[1].(hcl.TraverseAttr)
	p, ok2 := t[2].(hcl.TraverseAttr)
	if !ok1 || !ok2 || p.Name != "path" {
		return ""
	}
	return x.Name
}

// tgLocal: Terragrunt locals of every file merged into a unit share one namespace. Two files
// defining the same name merge into one node (over-approximation, never a miss).
func tgLocal(u *unit, name string) graph.ID {
	return graph.ID{Unit: u.name, Module: "terragrunt", Ref: "local." + name}
}

func wireUnit(g *graph.Graph, u *unit, failed map[string]bool, stacks map[string]*stack, srcs *sources) {
	// Stack values: nodes in the unit, fed from the stack file's expressions. Before
	// locals: a local may read values.x.
	for name, expr := range u.values {
		id := graph.ID{Unit: u.name, Module: "terragrunt", Ref: "values." + name}
		g.AddNode(graph.Node{ID: id, Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", expr.Range().Filename, expr.Range().Start.Line), Hash: srcs.hash(expr.Range())})
		from := u.stack
		if u.valuesFrom != nil {
			from = u.valuesFrom
		}
		stackRefsInto(g, from, expr, []graph.ID{id})
	}
	// Dependency blocks are nodes too: editing one (config_path, mocks) reaches every input
	// that reads it, even though those inputs' text did not change.
	for label, r := range u.depBlocks {
		g.AddNode(graph.Node{ID: depNode(u, label), Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", r.Filename, r.Start.Line), Hash: srcs.hash(r)})
	}
	w := wiring{g: g, u: u, failed: failed, stacks: stacks}
	// Terragrunt locals are nodes in the unit, module "terragrunt".
	type pending struct {
		target graph.ID
		expr   hclsyntax.Expression
	}
	var todo []pending
	for _, f := range u.files {
		for _, b := range f.body.Blocks {
			if b.Type == "locals" {
				for name, a := range b.Body.Attributes {
					id := tgLocal(u, name)
					// Files it reads (file(), read_terragrunt_config, nested reads) are part of
					// its content, though the expression text does not change when they do.
					h := srcs.withReads(srcs.hash(a.SrcRange), f.scope, a.Expr)
					g.AddNode(graph.Node{ID: id, Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", a.SrcRange.Filename, a.SrcRange.Start.Line), Hash: h})
					todo = append(todo, pending{id, a.Expr})
				}
			}
		}
	}
	for _, p := range todo {
		w.refsInto(p.expr, u.deps, []graph.ID{p.target}, 0)
	}
	if u.sourceAt != nil {
		// terraform.source picks the module and its revision: a change to it (a ?ref= bump,
		// or a reference such as values.version) may change anything in the unit.
		id := graph.ID{Unit: u.name, Module: "terragrunt", Ref: "terraform.source"}
		g.AddNode(graph.Node{ID: id, Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", u.sourceAt.Filename, u.sourceAt.Start.Line), Hash: srcs.hash(*u.sourceAt)})
		if u.sourceExpr != nil {
			w.refsInto(u.sourceExpr, u.deps, []graph.ID{id}, 0)
		}
		var all []graph.ID
		for _, n := range g.Nodes(func(n graph.Node) bool { return n.ID.Unit == u.name && n.ID.Module != "terragrunt" }) {
			all = append(all, n.ID)
		}
		g.Widen(id, all, "terraform.source (module revision): a change to it puts the whole unit in the blast")
	}
	// Unknown values inside generated Terraform reach everything the generated file declares.
	for _, gen := range u.generated {
		var targets []graph.ID
		for _, n := range g.Nodes(func(n graph.Node) bool { return n.ID.Unit == u.name && strings.HasPrefix(n.Pos, gen.file+":") }) {
			targets = append(targets, n.ID)
		}
		w.refsInto(gen.expr, u.deps, targets, 0) // u.deps holds every merged file's dependencies
	}
	// inputs: every file's definition of a key is wired. Which one wins depends on include
	// order and merge strategy (the blind Azure corpus showed a later include beating root.hcl);
	// wiring all of them over-approximates and never misses.
	// Everything else in the unit's configuration that can carry a value into the run:
	// extra_arguments (env_vars TF_VAR_x, -var), hooks, generated non-.tf files (.auto.tfvars),
	// remote_state, ... One node per unit, widened over every root variable and reported.
	other := graph.ID{Unit: u.name, Module: "terragrunt", Ref: "other-channels"}
	otherHashes := []string{"other"}
	for _, f := range u.files {
		for _, e := range otherExprs(f.body) {
			otherHashes = append(otherHashes, srcs.withReads(srcs.hash(e.Range()), f.scope, e))
		}
	}
	sort.Strings(otherHashes) // expressions come from maps: order must not matter
	g.AddNode(graph.Node{ID: other, Kind: graph.Local, Pos: u.dir, Hash: combine(otherHashes)})
	for _, f := range u.files {
		w := w
		w.stackLocal = f.stack
		for _, e := range otherExprs(f.body) {
			if len(e.Variables()) > 0 {
				w.refsInto(e, u.deps, []graph.ID{other}, 0)
			}
		}
	}
	// Widened whenever the unit has such a channel, not only when one references something:
	// an edit to a literal (-var in=one -> in=two, a generated .tfvars, a file() it reads)
	// seeds this node, and must reach the variables (blast missed it before 2026-12-02).
	if len(otherHashes) > 1 {
		g.Widen(other, w.allVars(), "a value reaches the run outside inputs (extra_arguments, hooks, generated .tfvars, ...): every root variable of the unit")
	}
	// outputs { output "x" { mock_value = ... } } (experimental outputs-block; Terragrunt docs,
	// hcl/blocks/outputs): the values dependents read for output x until the unit has real
	// ones. A mock edit reaches the dependents that read x, never the unit's own resources:
	// node outputs.x feeds output.x. mock_strategy (which commands may use the mocks) feeds
	// every mock. Every file's block is wired (include merges: over-approximation).
	for _, f := range u.files {
		w := w
		w.stackLocal = f.stack
		for _, ob := range f.body.Blocks {
			if ob.Type != "outputs" {
				continue
			}
			var mocks []graph.ID
			var strategy []*hclsyntax.Block
			for _, b := range ob.Body.Blocks {
				switch {
				case b.Type == "output" && len(b.Labels) == 1:
					id := graph.ID{Unit: u.name, Module: "terragrunt", Ref: "outputs." + b.Labels[0]}
					g.AddNode(graph.Node{ID: id, Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", b.DefRange().Filename, b.DefRange().Start.Line), Hash: srcs.withReads(srcs.hash(b.Range()), f.scope, b.Body)})
					for _, a := range b.Body.Attributes {
						w.refsInto(a.Expr, u.deps, []graph.ID{id}, 0)
					}
					if out := (graph.ID{Unit: u.name, Ref: "output." + b.Labels[0]}); g.Has(out) {
						g.AddEdge(id, out, graph.UnitInput)
					}
					mocks = append(mocks, id)
				case b.Type == "mock_strategy":
					strategy = append(strategy, b)
				}
			}
			for _, b := range strategy {
				id := graph.ID{Unit: u.name, Module: "terragrunt", Ref: "outputs.mock_strategy"}
				g.AddNode(graph.Node{ID: id, Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", b.DefRange().Filename, b.DefRange().Start.Line), Hash: srcs.hash(b.Range())})
				for _, a := range b.Body.Attributes {
					w.refsInto(a.Expr, u.deps, []graph.ID{id}, 0)
				}
				for _, m := range mocks {
					g.AddEdge(id, m, graph.UnitInput)
				}
			}
		}
	}
	// An input's own text is part of its variable's content: folded into var.<key>'s hash.
	inputHash := map[string][]string{} // key ("" = every variable) -> hashes
	for _, f := range u.files {
		a, ok := f.body.Attributes["inputs"]
		if !ok {
			continue
		}
		w := w
		w.stackLocal = f.stack
		obj, ok := a.Expr.(*hclsyntax.ObjectConsExpr)
		if !ok {
			// Not an object literal (merge(), a local...): every reference may feed every input.
			w.refsInto(a.Expr, u.deps, w.allVars(), 0)
			inputHash[""] = append(inputHash[""], srcs.withReads(srcs.hash(a.Expr.Range()), f.scope, a.Expr))
			continue
		}
		for _, item := range obj.Items {
			key := objKey(item.KeyExpr)
			r := hcl.RangeBetween(item.KeyExpr.Range(), item.ValueExpr.Range())
			if key == "" {
				w.refsInto(item.ValueExpr, u.deps, w.allVars(), 0)
				inputHash[""] = append(inputHash[""], srcs.withReads(srcs.hash(r), f.scope, item.ValueExpr))
				continue
			}
			w.refsInto(item.ValueExpr, u.deps, []graph.ID{{Unit: u.name, Ref: "var." + key}}, 0)
			inputHash[key] = append(inputHash[key], srcs.withReads(srcs.hash(r), f.scope, item.ValueExpr))
		}
	}
	for _, v := range w.allVars() {
		key := strings.TrimPrefix(v.Ref, "var.")
		extra := append(append([]string{}, inputHash[""]...), inputHash[key]...)
		if len(extra) == 0 {
			continue
		}
		n, _ := g.Node(v)
		if n.Hash != "" {
			n.Hash = combine(append([]string{n.Hash}, extra...))
		}
		g.AddNode(n)
	}
	// Unit-level dependencies for the preview floor. skip_outputs makes a dependency
	// ordering-only; one whose outputs reach nothing in the unit (never read, or read into a
	// variable the module does not declare) is kept by the floor itself (graph.Kept).
	addUnitDeps(g, u, stacks, func(label string) bool { return u.skipOut[depBase(label)] }, false)
}

// addUnitDeps records u's unit-level dependencies; ordering says whether a dependency block
// (by label) is ordering-only, readsOrdering the same for dependencies of files read with
// read_terragrunt_config. dependencies { paths } are always ordering-only.
func addUnitDeps(g *graph.Graph, u *unit, stacks map[string]*stack, ordering func(label string) bool, readsOrdering bool) {
	addDep := func(on string, ordering bool) {
		if s := stacks[on]; s != nil {
			for _, m := range stackUnits(s) {
				g.AddUnitDependency(u.name, m, ordering)
			}
			return
		}
		g.AddUnitDependency(u.name, on, ordering)
	}
	for label, on := range u.deps {
		addDep(on, ordering(label))
	}
	for _, rf := range u.reads {
		for _, on := range rf.deps {
			addDep(on, readsOrdering) // local.x.dependency: data for a readable unit (over-approximation)
		}
	}
	for _, on := range u.orderOnly {
		addDep(on, true)
	}
}

// stackUnits lists every unit of a stack, nested stacks included.
func stackUnits(s *stack) []string {
	var out []string
	for _, u := range s.units {
		out = append(out, u)
	}
	for _, c := range s.children {
		out = append(out, stackUnits(c)...)
	}
	return out
}

func depNode(u *unit, label string) graph.ID {
	return graph.ID{Unit: u.name, Module: "terragrunt", Ref: "dependency." + label}
}

// sources reads configuration files once per load for content hashes.
type sources struct{ files map[string][]byte }

func (s *sources) hash(r hcl.Range) string {
	b, ok := s.files[r.Filename]
	if !ok {
		b, _ = fsread.Read(r.Filename, fsread.MaxConfig) // missing -> empty -> "" (unknown, treated as changed)
		s.files[r.Filename] = b
	}
	return hclread.HashRange(b, r)
}

// fileHash is the content hash of a whole file (comments and formatting ignored).
func (s *sources) fileHash(path string) string {
	b, ok := s.files[path]
	if !ok {
		b, _ = fsread.Read(path, fsread.MaxConfig)
		s.files[path] = b
	}
	if len(b) == 0 {
		return ""
	}
	return hclread.HashRange(b, hcl.Range{Filename: path, Start: hcl.InitialPos, End: hcl.Pos{Byte: len(b)}})
}

func combine(hs []string) string {
	for _, h := range hs {
		if h == "" {
			return "" // any unknown part makes the whole unknown
		}
	}
	return strings.Join(hs, "+")
}

func objKey(e hclsyntax.Expression) string {
	if k := hcl.ExprAsKeyword(e); k != "" {
		return k
	}
	if v, d := e.Value(nil); !d.HasErrors() && v.Type().FriendlyName() == "string" {
		return v.AsString()
	}
	return ""
}

type wiring struct {
	g          *graph.Graph
	u          *unit
	failed     map[string]bool
	stackLocal *stack            // non-nil while wiring an autoinclude body: local.x is the stack's
	stacks     map[string]*stack // stack name (its generated directory) -> stack
}

func (w wiring) allVars() []graph.ID {
	var all []graph.ID
	for _, n := range w.g.Nodes(func(n graph.Node) bool { return n.ID.Unit == w.u.name && n.ID.Module == "" && n.Kind == graph.Variable }) {
		all = append(all, n.ID)
	}
	return all
}

// unresolved records a reference we could not follow, so it is reported, not dropped.
func (w wiring) unresolved(ref string, targets []graph.ID) {
	for _, tg := range targets {
		w.g.AddEdge(graph.ID{Unit: w.u.name, Module: "terragrunt", Ref: ref}, tg, graph.UnitInput)
	}
}

// depOutputs: the nodes for dependency outputs `rest` (outputs.<k>... or nothing) of the
// dependency unit dep. A failed unit contributes its unreadable node.
func (w wiring) depOutputs(dep string, rest []string) []graph.ID {
	if w.failed[dep] {
		return []graph.ID{{Unit: dep, Ref: Unreadable}}
	}
	if s := w.stacks[dep]; s != nil {
		return w.stackOutputs(s, rest)
	}
	if len(rest) >= 2 && rest[0] == "outputs" {
		return []graph.ID{{Unit: dep, Ref: "output." + rest[1]}}
	}
	var out []graph.ID // dependency.x or dependency.x.outputs: every output
	for _, n := range w.g.Nodes(func(n graph.Node) bool { return n.ID.Unit == dep && n.ID.Module == "" && n.Kind == graph.Output }) {
		out = append(out, n.ID)
	}
	if len(out) == 0 {
		out = []graph.ID{{Unit: dep, Ref: "output.*"}} // records unresolved
	}
	return out
}

// refsInto adds an edge from every dependency output or Terragrunt local expr refers to,
// into each target. deps is the dependency namespace of the file the expression is in.
func (w wiring) refsInto(expr hclsyntax.Expression, deps map[string]string, targets []graph.ID, depth int) {
	if depth > 8 {
		w.unresolved("(reference chain too deep)", targets)
		return
	}
	for _, t := range expr.Variables() {
		parts := traversalParts(t)
		var froms []graph.ID
		switch parts[0] {
		case "dependency":
			if len(parts) < 2 {
				continue
			}
			dep, ok := deps[parts[1]]
			if !ok && !w.u.expanded[parts[1]] {
				w.unresolved("dependency."+parts[1], targets)
				continue
			}
			if ok {
				froms = w.depOutputs(dep, parts[2:])
			} else if d, one := instanceDep(deps, parts); one {
				froms = w.depOutputs(d, parts[3:]) // dependency.x["k"]...: that instance
			} else {
				// dependency.x as a whole (a for over it), or a key we cannot read: every
				// instance's outputs. Zero instances: nothing to reach.
				var keys []string
				for k := range deps {
					if depBase(k) == parts[1] && k != parts[1] {
						keys = append(keys, k)
					}
				}
				sort.Strings(keys)
				for _, k := range keys {
					froms = append(froms, w.depOutputs(deps[k], nil)...)
				}
			}
			if id := depNode(w.u, parts[1]); w.g.Has(id) {
				froms = append(froms, id)
			}
		case "local":
			if len(parts) < 2 {
				continue
			}
			if w.stackLocal != nil {
				froms = []graph.ID{stackNode(w.stackLocal, "local", parts[1])}
				break
			}
			froms = []graph.ID{tgLocal(w.u, parts[1])}
			if rf := w.u.reads[parts[1]]; rf != nil && len(parts) >= 3 {
				w.throughFile(rf, parts[2:], targets, depth)
			}
		case "include":
			if len(parts) < 3 {
				w.unresolved(strings.Join(parts, "."), targets)
				continue
			}
			inc := w.u.includes[parts[1]]
			if inc == nil {
				w.unresolved(strings.Join(parts[:2], "."), targets)
				continue
			}
			if parts[2] == "locals" && len(parts) >= 4 {
				froms = []graph.ID{tgLocal(w.u, parts[3])}
			} else {
				w.throughFile(inc, parts[2:], targets, depth)
			}
		case "values":
			// try(values.x, default) for a value the stack does not set: nothing to reach.
			if len(parts) < 2 {
				continue
			}
			if id := (graph.ID{Unit: w.u.name, Module: "terragrunt", Ref: "values." + parts[1]}); w.g.Has(id) {
				froms = []graph.ID{id}
			} else if all := (graph.ID{Unit: w.u.name, Module: "terragrunt", Ref: "values.*"}); w.g.Has(all) {
				froms = []graph.ID{all} // values was not an object literal
			}
		}
		for _, f := range froms {
			for _, tg := range targets {
				w.g.AddEdge(f, tg, graph.UnitInput)
			}
		}
	}
}

// throughFile follows <file>.dependency.X..., <file>.inputs[.k] or <file>.locals into the
// expressions of another file (an exposed include or a read_terragrunt_config result).
func (w wiring) throughFile(f *file, rest []string, targets []graph.ID, depth int) {
	switch rest[0] {
	case "dependency":
		if len(rest) < 2 {
			for _, dep := range f.deps {
				for _, from := range w.depOutputs(dep, nil) {
					for _, tg := range targets {
						w.g.AddEdge(from, tg, graph.UnitInput)
					}
				}
			}
			return
		}
		dep, ok := f.deps[rest[1]]
		if !ok {
			w.unresolved("file.dependency."+rest[1], targets)
			return
		}
		for _, from := range w.depOutputs(dep, rest[2:]) {
			for _, tg := range targets {
				w.g.AddEdge(from, tg, graph.UnitInput)
			}
		}
	case "inputs":
		a, ok := f.body.Attributes["inputs"]
		if !ok {
			return
		}
		if obj, isObj := a.Expr.(*hclsyntax.ObjectConsExpr); isObj && len(rest) >= 2 {
			for _, item := range obj.Items {
				if objKey(item.KeyExpr) == rest[1] {
					w.refsInto(item.ValueExpr, f.deps, targets, depth+1)
				}
			}
			return
		}
		w.refsInto(a.Expr, f.deps, targets, depth+1)
	case "locals":
		// Locals are evaluated before dependencies (Terragrunt), so they carry no dependency
		// outputs; a change to them is a change to the file, seeded as such.
	default:
		// terraform, remote_state, generate, ...: configuration, not values from dependencies.
	}
}

func traversalParts(t hcl.Traversal) []string {
	var parts []string
	for _, s := range t {
		switch s := s.(type) {
		case hcl.TraverseRoot:
			parts = append(parts, s.Name)
		case hcl.TraverseAttr:
			parts = append(parts, s.Name)
		case hcl.TraverseIndex:
			if s.Key.Type().FriendlyName() == "string" {
				parts = append(parts, s.Key.AsString())
			} else {
				return parts
			}
		default:
			return parts
		}
	}
	return parts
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

func includeLabel(u *unit, f *file) (string, bool) {
	for l, inc := range u.includes {
		if inc == f {
			return l, true
		}
	}
	return "", false
}

// stackOutputs resolves outputs[.unit|.stack...][.output] of a dependency on a stack directory.
func (w wiring) stackOutputs(s *stack, rest []string) []graph.ID {
	if len(rest) < 2 || rest[0] != "outputs" {
		var all []graph.ID // the whole aggregate: every unit of the stack, nested included
		for _, u := range s.units {
			all = append(all, w.depOutputs(u, nil)...)
		}
		for _, c := range s.children {
			all = append(all, w.stackOutputs(c, nil)...)
		}
		return all
	}
	key := rest[1]
	// An expanded unit or stack: outputs.label["key"]... is that instance; anything else
	// (the whole map, a for expression over it) reaches every instance.
	for _, kind := range []string{"unit.", "stack."} {
		insts, ok := s.expanded[kind+key]
		if !ok {
			continue
		}
		if len(rest) >= 3 {
			one := key + "[" + rest[2] + "]"
			if u, ok := s.units[one]; ok {
				return w.depOutputs(u, append([]string{"outputs"}, rest[3:]...))
			}
			if c, ok := s.children[one]; ok {
				return w.stackOutputs(c, append([]string{"outputs"}, rest[3:]...))
			}
		}
		var all []graph.ID
		for _, l := range insts {
			if u, ok := s.units[l]; ok {
				all = append(all, w.depOutputs(u, nil)...)
			} else if c, ok := s.children[l]; ok {
				all = append(all, w.stackOutputs(c, nil)...)
			}
		}
		return all
	}
	if u, ok := s.units[key]; ok {
		return w.depOutputs(u, append([]string{"outputs"}, rest[2:]...))
	}
	if c, ok := s.children[key]; ok {
		return w.stackOutputs(c, append([]string{"outputs"}, rest[2:]...))
	}
	return []graph.ID{{Unit: s.name, Ref: "output." + key}} // records unresolved
}

// otherExprs returns the expressions of a Terragrunt file that are not modelled precisely
// elsewhere: everything except locals, inputs, include, dependency/dependencies blocks,
// terraform.source and generate blocks that write Terraform (.tf/.tofu).
func otherExprs(body *hclsyntax.Body) []hclsyntax.Expression {
	var out []hclsyntax.Expression
	var walk func(b *hclsyntax.Body, skip map[string]bool)
	walk = func(b *hclsyntax.Body, skip map[string]bool) {
		for name, a := range b.Attributes {
			if !skip[name] {
				out = append(out, a.Expr)
			}
		}
		for _, nb := range b.Blocks {
			walk(nb.Body, nil)
		}
	}
	for name, a := range body.Attributes {
		if name != "inputs" {
			out = append(out, a.Expr)
		}
	}
	for _, b := range body.Blocks {
		switch b.Type {
		case "locals", "include", "dependency", "dependencies", "outputs":
		case "terraform":
			walk(b.Body, map[string]bool{"source": true})
		case "generate":
			if p := literal(b.Body.Attributes["path"]); strings.HasSuffix(p, ".tf") || strings.HasSuffix(p, ".tofu") {
				continue
			}
			walk(b.Body, nil)
		default:
			walk(b.Body, nil)
		}
	}
	return out
}
