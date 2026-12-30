package tgread

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// stack is one terragrunt.stack.hcl, as generated at a directory. Its locals and values are
// nodes in a pseudo-unit named after that directory, module "stack"; unit and nested-stack
// values refer to them.
type stack struct {
	name   string
	locals map[string]hclsyntax.Expression
	values map[string]hclsyntax.Expression // set by the parent stack block, read as values.x
	parent *stack
	// For dependency blocks that target the stack directory: outputs are keyed by unit name,
	// then nested stack name (Terragrunt docs, experiments/stack-dependencies).
	units    map[string]string   // unit label -> unit name ("label[key]" per expanded instance)
	children map[string]*stack   // stack label -> nested stack ("label[key]" per instance)
	expanded map[string][]string // "unit.label" / "stack.label" of an expanded block -> its instance labels
	// valuesFrom: the stack file the values expressions are written in: the parent, or the
	// grandparent for a nested stack that a stack-level autoinclude adds. nil = parent.
	valuesFrom *stack
}

// added holds the unit and stack blocks of a stack block's autoinclude (Terragrunt docs,
// hcl/blocks/autoinclude "Stack-level autoinclude"): they are added to the nested stack, a
// same-named block there is replaced, and their expressions resolve in the declaring stack
// file (checked on Terragrunt 1.2.3: it writes them out already evaluated).
type added struct {
	blocks []*hclsyntax.Block
	scope  evalScope // the declaring stack's scope, for its instance
	stack  *stack    // the declaring stack
}

func stackNode(s *stack, kind, name string) graph.ID {
	return graph.ID{Unit: s.name, Module: "stack", Ref: kind + "." + name}
}

// readStack reads a stack file found at srcDir and generated at genDir (the same directory
// for a stack file in the live tree). Per the Terragrunt docs (reference/hcl/blocks/unit,
// stack, autoinclude): a unit or stack is generated at <genDir>/.terragrunt-stack/<path> (or
// <genDir>/<path> with no_dot_terragrunt_stack) from its source; values become values.<k>;
// a unit's autoinclude is merged into the unit and wins on conflicting keys. A failure is
// reported for the stack and the rest of the tree still loads.
func readStack(live, genDir, srcDir string, parent *stack, values map[string]hclsyntax.Expression, valuesVal cty.Value, add *added, opts Options) ([]*stack, []*unit, []Failure) {
	name, _ := filepath.Rel(live, genDir)
	name = filepath.ToSlash(name)
	fail := func(err error) ([]*stack, []*unit, []Failure) {
		return nil, nil, []Failure{{Unit: name, Err: fmt.Errorf("stack: %w", err), fromStack: true}}
	}
	body, err := parse(filepath.Join(srcDir, "terragrunt.stack.hcl"))
	if err != nil {
		return fail(err)
	}
	s := &stack{name: name, locals: map[string]hclsyntax.Expression{}, values: values, parent: parent,
		units: map[string]string{}, children: map[string]*stack{}, expanded: map[string][]string{}}
	opts.fs = opts.fs.with(genDir, srcDir) // a generated stack directory is a copy of its source
	scope := evalScope{fs: opts.fs, unitDir: genDir, tgDir: genDir, fileDir: srcDir, values: valuesVal}
	scope.locals = fileLocals(body, scope)
	// include "x" { path = ... } adds the included file's unit and stack blocks, evaluated in
	// this stack's scope (Terragrunt docs, hcl/blocks/include, "Includes in stack files").
	blocks, err := stackBlocks(body, scope, srcDir)
	if err != nil {
		return fail(err)
	}
	fromParent := map[*hclsyntax.Block]bool{}
	if add != nil {
		for _, ab := range add.blocks {
			fromParent[ab] = true
			replaced := false
			for i, b := range blocks {
				if b.Type == ab.Type && len(b.Labels) == 1 && b.Labels[0] == ab.Labels[0] {
					blocks[i], replaced = ab, true
				}
			}
			if !replaced {
				blocks = append(blocks, ab)
			}
		}
	}
	// base: the scope a block's own expressions resolve in.
	base := func(b *hclsyntax.Block) evalScope {
		if fromParent[b] {
			return add.scope
		}
		return scope
	}
	// where: the generated directory. path is evaluated per instance, so an expanded block can
	// use each.key or count.index in it (Terragrunt docs, hcl/blocks/expansion).
	where := func(b *hclsyntax.Block, sc evalScope) (string, error) {
		a := b.Body.Attributes["path"]
		if a == nil || len(b.Labels) != 1 {
			return "", fmt.Errorf("%s block without a static path", b.Type)
		}
		p, err := sc.evalString(a.Expr)
		if err != nil || p == "" {
			return "", fmt.Errorf("%s %q: path is not static", b.Type, b.Labels[0])
		}
		if a, ok := b.Body.Attributes["no_dot_terragrunt_stack"]; ok {
			if v, d := a.Expr.Value(nil); !d.HasErrors() && v.True() {
				return filepath.Join(genDir, p), nil
			}
		}
		return filepath.Join(genDir, ".terragrunt-stack", p), nil
	}
	source := func(b *hclsyntax.Block, sc evalScope) (string, error) {
		a := b.Body.Attributes["source"]
		if a == nil {
			return "", fmt.Errorf("%s %q: no source", b.Type, b.Labels[0])
		}
		src, err := sc.evalString(a.Expr)
		if err != nil {
			return "", fmt.Errorf("%s %q: source: %w", b.Type, b.Labels[0], err)
		}
		// A relative source resolves against the stack's generated directory, also for a block
		// from an included file (checked on Terragrunt 1.2.3: it copies <genDir>/<source>).
		ms, err := resolveSource(genDir, src, opts, opts.fs)
		return ms.dir, err
	}
	// One component per unit or stack block, or per instance of an expanded one. An instance is
	// addressed as label[key]: unit.label["key"].path, dependency outputs.label["key"].
	type component struct {
		b      *hclsyntax.Block
		label  string // "app", or "app[web]" for an instance
		vars   map[string]cty.Value
		gd     string
		gdErr  error
		instOf string // the block label when expanded
	}
	var comps []component
	siblings := map[string]string{} // unit label -> unit name
	unitPaths, stackPaths := map[string]cty.Value{}, map[string]cty.Value{}
	instPaths := map[string]map[string]map[string]cty.Value{"unit": {}, "stack": {}} // kind -> label -> key -> {path}
	genBy := map[string]string{}                                                     // generated dir -> component
	for _, b := range blocks {
		switch b.Type {
		case "locals":
			for k, a := range b.Body.Attributes {
				s.locals[k] = a.Expr
			}
			continue
		case "unit", "stack":
		default:
			continue
		}
		if len(b.Labels) != 1 {
			return fail(fmt.Errorf("%s block without one label", b.Type))
		}
		insts, expanded := []instance{{}}, false
		for _, nb := range b.Body.Blocks {
			if nb.Type == "expansion" {
				is, err := expansionInstances(nb, base(b).ctx(), fmt.Sprintf("%s %q", b.Type, b.Labels[0]))
				if err != nil {
					return fail(err)
				}
				insts, expanded = is, true
			}
		}
		if expanded {
			instPaths[b.Type][b.Labels[0]] = map[string]cty.Value{}
			s.expanded[b.Type+"."+b.Labels[0]] = nil
		}
		for _, in := range insts {
			sc := base(b)
			sc.iter = in.vars
			c := component{b: b, label: b.Labels[0], vars: in.vars}
			if expanded {
				c.label, c.instOf = b.Labels[0]+"["+in.key+"]", b.Labels[0]
				s.expanded[b.Type+"."+b.Labels[0]] = append(s.expanded[b.Type+"."+b.Labels[0]], c.label)
			}
			c.gd, c.gdErr = where(b, sc)
			if c.gdErr != nil && b.Type == "unit" {
				return fail(c.gdErr)
			}
			if c.gdErr == nil {
				if other, dup := genBy[c.gd]; dup {
					// Terragrunt checks paths after expansion: a duplicate is an error.
					return fail(fmt.Errorf("%s %s and %s generate the same path", b.Type, other, c.label))
				}
				genBy[c.gd] = c.label
				obj := cty.ObjectVal(map[string]cty.Value{"path": cty.StringVal(c.gd)})
				switch {
				case expanded:
					instPaths[b.Type][b.Labels[0]][in.key] = obj
				case b.Type == "unit":
					unitPaths[b.Labels[0]] = obj
				default:
					stackPaths[b.Labels[0]] = obj
				}
			}
			if b.Type == "unit" {
				rel, _ := filepath.Rel(live, c.gd)
				siblings[c.label] = filepath.ToSlash(rel)
			}
			comps = append(comps, c)
		}
	}
	for kind, byLabel := range instPaths {
		for l, keys := range byLabel {
			if kind == "unit" {
				unitPaths[l] = cty.ObjectVal(keys)
			} else {
				stackPaths[l] = cty.ObjectVal(keys)
			}
		}
	}
	// unit.<name>.path / stack.<name>.path: the generated directory (Terragrunt docs,
	// hcl/blocks/unit), usable in values and autoinclude.
	scope.paths = map[string]cty.Value{}
	if len(unitPaths) > 0 {
		scope.paths["unit"] = cty.ObjectVal(unitPaths)
	}
	if len(stackPaths) > 0 {
		scope.paths["stack"] = cty.ObjectVal(stackPaths)
	}
	scope.locals = fileLocals(body, scope)
	for l, n := range siblings {
		s.units[l] = n
	}
	stacks := []*stack{s}
	var units []*unit
	var failed []Failure
	for _, c := range comps {
		b := c.b
		sc := base(b)
		sc.iter = c.vars
		if a, ok := b.Body.Attributes["enabled"]; ok {
			// Statically false: Terragrunt does not generate the component (evaluated per
			// instance, so it can read each.key). Unknown (get_env...): unreadable, reported.
			v, d := a.Expr.Value(sc.ctx())
			if d.HasErrors() || !v.IsWhollyKnown() || v.IsNull() || v.Type() != cty.Bool {
				unit := name
				if n := siblings[c.label]; n != "" {
					unit = n
				}
				failed = append(failed, Failure{Unit: unit, Err: fmt.Errorf("%s %q: enabled is not a static boolean", b.Type, c.label), fromStack: true})
				continue
			}
			if v.False() {
				continue
			}
		}
		vals, err := objectItems(b.Body.Attributes["values"])
		if err != nil {
			return fail(fmt.Errorf("%s %q: values: %w", b.Type, c.label, err))
		}
		src, err := source(b, sc)
		if err == nil {
			err = c.gdErr
		}
		gd := c.gd
		if b.Type == "stack" {
			if err != nil {
				rel, _ := filepath.Rel(live, gd)
				failed = append(failed, Failure{Unit: filepath.ToSlash(rel), Err: fmt.Errorf("stack %q: %w", c.label, err), fromStack: true})
				continue
			}
			var add2 *added
			for _, nb := range b.Body.Blocks {
				if nb.Type != "autoinclude" {
					continue
				}
				if len(nb.Body.Attributes) > 0 {
					return fail(fmt.Errorf("stack %q: autoinclude may hold only unit and stack blocks", c.label))
				}
				if add2 == nil {
					add2 = &added{scope: sc, stack: s}
				}
				for _, ib := range nb.Body.Blocks {
					if (ib.Type != "unit" && ib.Type != "stack") || len(ib.Labels) != 1 {
						// Terragrunt rejects a dependency here: a stack has none of its own.
						return fail(fmt.Errorf("stack %q: autoinclude may hold only unit and stack blocks, not %s", c.label, ib.Type))
					}
					add2.blocks = append(add2.blocks, ib)
				}
			}
			if _, statErr := os.Stat(filepath.Join(src, "terragrunt.stack.hcl")); statErr != nil {
				rel, _ := filepath.Rel(live, gd)
				failed = append(failed, Failure{Unit: filepath.ToSlash(rel), Err: fmt.Errorf("stack %q: %w", c.label, statErr), fromStack: true})
				continue
			}
			ss, us, fs := readStack(live, gd, src, s, vals, sc.evalValues(vals), add2, opts)
			if len(ss) > 0 {
				s.children[c.label] = ss[0]
				if fromParent[b] {
					ss[0].valuesFrom = add.stack
				}
			}
			stacks = append(stacks, ss...)
			units = append(units, us...)
			failed = append(failed, fs...)
			continue
		}
		uname := siblings[c.label]
		if err != nil {
			failed = append(failed, Failure{Unit: uname, Err: fmt.Errorf("unit %q: %w", c.label, err), fromStack: true})
			continue
		}
		var pre []*hclsyntax.Body
		for _, nb := range b.Body.Blocks {
			if nb.Type == "autoinclude" {
				pre = append(pre, nb.Body)
			}
		}
		uopts := opts
		uopts.values = sc.evalValues(vals)
		// A unit's own autoinclude resolves in this stack, also for a unit a stack-level
		// autoinclude added (Terragrunt resolves it in the next generation pass).
		stackScope := scope
		stackScope.iter = c.vars
		uopts.preScope, uopts.preStack = &stackScope, s
		u, err := readUnit(live, gd, src, pre, siblings, uopts)
		if err != nil {
			failed = append(failed, Failure{Unit: uname, Err: fmt.Errorf("unit %q: %w", c.label, err), fromStack: true})
			continue
		}
		u.stack = s
		u.values = vals
		if fromParent[b] {
			u.valuesFrom = add.stack
		}
		units = append(units, u)
	}
	return stacks, units, failed
}

// stackBlocks returns the stack file's blocks with every include expanded in place. An included file may hold only unit and stack blocks, and
// a label may not collide with one in the including file (Terragrunt fails on both).
func stackBlocks(body *hclsyntax.Body, scope evalScope, srcDir string) ([]*hclsyntax.Block, error) {
	var out []*hclsyntax.Block
	seen := map[string]bool{}
	for _, b := range body.Blocks {
		if (b.Type == "unit" || b.Type == "stack") && len(b.Labels) == 1 {
			seen[b.Type+"."+b.Labels[0]] = true
		}
	}
	for _, b := range body.Blocks {
		if b.Type != "include" {
			out = append(out, b)
			continue
		}
		a := b.Body.Attributes["path"]
		if a == nil {
			return nil, fmt.Errorf("include without path")
		}
		p, err := scope.evalString(a.Expr)
		if err != nil {
			return nil, fmt.Errorf("include path: %w", err)
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(srcDir, p)
		}
		inc, err := parse(scope.fs.real(p))
		if err != nil {
			return nil, fmt.Errorf("include: %w", err)
		}
		if len(inc.Attributes) > 0 {
			return nil, fmt.Errorf("include %s: only unit and stack blocks are allowed", p)
		}
		for _, ib := range inc.Blocks {
			if ib.Type != "unit" && ib.Type != "stack" {
				return nil, fmt.Errorf("include %s: a %s block is not allowed in an included stack file", p, ib.Type)
			}
			if len(ib.Labels) == 1 && seen[ib.Type+"."+ib.Labels[0]] {
				return nil, fmt.Errorf("include %s: %s %q collides with the including file", p, ib.Type, ib.Labels[0])
			}
			if len(ib.Labels) == 1 {
				seen[ib.Type+"."+ib.Labels[0]] = true
			}
			out = append(out, ib)
		}
	}
	return out, nil
}

// objectItems returns an object literal's items by key; nil attribute -> empty map.
func objectItems(a *hclsyntax.Attribute) (map[string]hclsyntax.Expression, error) {
	out := map[string]hclsyntax.Expression{}
	if a == nil {
		return out, nil
	}
	obj, ok := a.Expr.(*hclsyntax.ObjectConsExpr)
	if !ok {
		// merge(...), a local...: keys unknown. "*" stands for every key; every reference in
		// the expression feeds it (widening, see values lookups).
		out["*"] = a.Expr
		return out, nil
	}
	for _, item := range obj.Items {
		if k := objKey(item.KeyExpr); k != "" {
			out[k] = item.ValueExpr
		} else {
			return nil, fmt.Errorf("non-static key")
		}
	}
	return out, nil
}

func wireStack(g *graph.Graph, s *stack, srcs *sources) {
	for k, expr := range s.locals {
		g.AddNode(graph.Node{ID: stackNode(s, "local", k), Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", expr.Range().Filename, expr.Range().Start.Line), Hash: srcs.hash(expr.Range())})
	}
	for k, expr := range s.values {
		g.AddNode(graph.Node{ID: stackNode(s, "values", k), Kind: graph.Local, Pos: fmt.Sprintf("%s:%d", expr.Range().Filename, expr.Range().Start.Line), Hash: srcs.hash(expr.Range())})
	}
	for k, expr := range s.locals {
		stackRefsInto(g, s, expr, []graph.ID{stackNode(s, "local", k)})
	}
	// A nested stack's values are expressions of the parent stack file.
	from := s.parent
	if s.valuesFrom != nil {
		from = s.valuesFrom
	}
	for k, expr := range s.values {
		stackRefsInto(g, from, expr, []graph.ID{stackNode(s, "values", k)})
	}
}

// stackRefsInto adds edges from the stack locals and values expr refers to. unit.<x>.path is a
// fixed path, not a value that changes with configuration; get_env() and friends are external.
func stackRefsInto(g *graph.Graph, s *stack, expr hclsyntax.Expression, targets []graph.ID) {
	if s == nil {
		return
	}
	for _, t := range expr.Variables() {
		root := t.RootName()
		if (root != "local" && root != "values") || len(t) < 2 {
			continue
		}
		a, ok := t[1].(hcl.TraverseAttr)
		if !ok {
			continue
		}
		from := stackNode(s, root, a.Name)
		if root == "values" && !g.Has(from) && g.Has(stackNode(s, "values", "*")) {
			from = stackNode(s, "values", "*")
		}
		for _, tg := range targets {
			g.AddEdge(from, tg, graph.UnitInput)
		}
	}
}
