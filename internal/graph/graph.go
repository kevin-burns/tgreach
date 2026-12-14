// Package graph is the domain: a dependency graph over infrastructure-code blocks across
// Terragrunt units, and the blast/cone walks over it.
//
// It knows nothing about HCL, Terraform, Terragrunt, files or storage. Readers (adapters)
// translate configuration into AddNode/AddEdge calls; everything here is testable without
// Terraform installed.
//
// Vocabulary:
//   - seed:     a node a change touches directly.
//   - blast:    every node that consumes a seed, transitively (walk dependents).
//   - cone:     every node the blast needs as input, transitively (walk dependencies).
//   - widening: an edge added because precise analysis was not possible. It keeps the
//     blast sound (no misses) at the cost of precision, and is always reported.
package graph

import "sort"

// Kind classifies a node.
type Kind string

const (
	Resource   Kind = "resource"
	Data       Kind = "data"
	Variable   Kind = "variable"
	Local      Kind = "local"
	Output     Kind = "output"
	ModuleCall Kind = "module"
	Provider   Kind = "provider"
)

// ID identifies a block: the Terragrunt unit, the module path inside it ("" for the root
// module, "module.a.module.b" for nested calls) and the block's own reference
// ("aws_instance.app", "var.x", "local.y", "output.z", "data.aws_ami.base", "module.subnet",
// "provider.aws").
type ID struct {
	Unit   string
	Module string
	Ref    string
}

func (id ID) String() string {
	if id.Module == "" {
		return id.Unit + ":" + id.Ref
	}
	return id.Unit + ":" + id.Module + "." + id.Ref
}

// Node is a block in the configuration.
type Node struct {
	ID   ID
	Kind Kind
	Pos  string // file:line, for the report
	// Hash identifies the block's content (opaque; the adapter that read it decides what
	// counts as a change). Empty means unknown, which Changed treats as changed.
	Hash string
}

// Reason says why an edge exists.
type Reason string

const (
	Reference          Reason = "reference"            // an expression refers to the block
	ReplaceTriggeredBy Reason = "replace_triggered_by" // lifecycle trigger
	DependsOn          Reason = "depends_on"
	ProviderConfig     Reason = "provider"      // resource uses this provider configuration
	ModuleInput        Reason = "module_input"  // caller expression -> child var
	ModuleOutput       Reason = "module_output" // child output -> caller's reference
	UnitInput          Reason = "unit_input"    // dependency output -> downstream unit var
	Widened            Reason = "widened"       // see Widening
)

// Widening records why precision was given up.
type Widening struct {
	At   ID
	Why  string
	Into int // how many nodes the widening reaches
}

// Graph is a directed graph: an edge points from a dependency to its dependent.
type Graph struct {
	nodes      map[ID]Node
	out        map[ID]map[ID][]Reason // dependency -> dependents -> why (sorted, no duplicates)
	in         map[ID]map[ID][]Reason // dependent -> dependencies -> why
	widenings  []Widening
	unresolved map[ID][]string // references that matched no node, per referring node
	// Unit level: dependent -> dependency -> ordering-only (no data edge we can reason with),
	// and units whose configuration could not be read -> their dependencies are known.
	unitDeps   map[string]map[string]bool
	unreadable map[string]bool
}

func New() *Graph {
	return &Graph{
		nodes:      map[ID]Node{},
		out:        map[ID]map[ID][]Reason{},
		in:         map[ID]map[ID][]Reason{},
		unresolved: map[ID][]string{},
		unitDeps:   map[string]map[string]bool{},
		unreadable: map[string]bool{},
	}
}

// AddNode adds or replaces a node.
func (g *Graph) AddNode(n Node) { g.nodes[n.ID] = n }

// Has reports whether a node exists.
func (g *Graph) Has(id ID) bool { _, ok := g.nodes[id]; return ok }

// Node returns a node.
func (g *Graph) Node(id ID) (Node, bool) { n, ok := g.nodes[id]; return n, ok }

// AddEdge records that dependent depends on dependency. Both must exist; an edge to an
// unknown dependency is recorded as unresolved rather than silently dropped. Recording the
// same edge for another reason adds the reason: readers walk attributes in map order, so
// keeping only the first would make the reason vary from run to run.
func (g *Graph) AddEdge(dependency, dependent ID, why Reason) {
	if !g.Has(dependency) {
		g.unresolved[dependent] = append(g.unresolved[dependent], dependency.String())
		return
	}
	if !g.Has(dependent) {
		// e.g. a Terragrunt input for a variable the module does not declare: Terraform
		// ignores it, so there is nothing to reach. Recorded, not fatal.
		g.unresolved[dependent] = append(g.unresolved[dependent], "(dependent missing) <- "+dependency.String())
		return
	}
	if dependency == dependent {
		return
	}
	if g.out[dependency] == nil {
		g.out[dependency] = map[ID][]Reason{}
	}
	if g.in[dependent] == nil {
		g.in[dependent] = map[ID][]Reason{}
	}
	rs := g.out[dependency][dependent]
	i := sort.Search(len(rs), func(i int) bool { return rs[i] >= why })
	if i < len(rs) && rs[i] == why {
		return
	}
	rs = append(rs[:i:i], append([]Reason{why}, rs[i:]...)...)
	g.out[dependency][dependent] = rs
	g.in[dependent][dependency] = rs
}

// Widen makes every node in `into` depend on `at`, recording why. Used when a change to `at`
// may affect nodes the analysis cannot pin down (e.g. a module call's for_each: keys may be
// new, so every block inside the module is in the blast).
func (g *Graph) Widen(at ID, into []ID, why string) {
	n := 0
	for _, d := range into {
		if d != at && g.Has(d) {
			g.AddEdge(at, d, Widened)
			n++
		}
	}
	g.widenings = append(g.widenings, Widening{At: at, Why: why, Into: n})
}

// Nodes returns all nodes matching keep (nil keeps all), sorted by ID.
func (g *Graph) Nodes(keep func(Node) bool) []Node {
	var ns []Node
	for _, n := range g.nodes {
		if keep == nil || keep(n) {
			ns = append(ns, n)
		}
	}
	sort.Slice(ns, func(i, j int) bool { return ns[i].ID.String() < ns[j].ID.String() })
	return ns
}

// Blast returns the seeds and every node that depends on them, transitively.
func (g *Graph) Blast(seeds []ID) []ID { return g.walk(seeds, g.out) }

// Cone returns the given nodes and every node they depend on, transitively.
func (g *Graph) Cone(of []ID) []ID { return g.walk(of, g.in) }

func (g *Graph) walk(start []ID, adj map[ID]map[ID][]Reason) []ID {
	seen := map[ID]bool{}
	queue := []ID{}
	for _, s := range start {
		if g.Has(s) && !seen[s] {
			seen[s] = true
			queue = append(queue, s)
		}
	}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		for d := range adj[n] {
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
	}
	out := make([]ID, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// WideningsReaching returns the widenings whose origin is in the given set: the places where
// a blast lost precision.
func (g *Graph) WideningsReaching(set []ID) []Widening {
	in := map[ID]bool{}
	for _, id := range set {
		in[id] = true
	}
	var ws []Widening
	for _, w := range g.widenings {
		if in[w.At] {
			ws = append(ws, w)
		}
	}
	return ws
}

// Unresolved returns references that matched no node, keyed by the referring node.
func (g *Graph) Unresolved() map[ID][]string { return g.unresolved }

// EdgeCount is for reports and tests.
func (g *Graph) EdgeCount() int {
	n := 0
	for _, m := range g.out {
		n += len(m)
	}
	return n
}

// Edge is one dependency edge with every reason it was recorded for.
type Edge struct {
	Dependency, Dependent ID
	Reasons               []Reason // sorted
}

// Edges returns every edge, sorted by dependency then dependent.
func (g *Graph) Edges() []Edge {
	var es []Edge
	for from, tos := range g.out {
		for to, rs := range tos {
			es = append(es, Edge{Dependency: from, Dependent: to, Reasons: append([]Reason(nil), rs...)})
		}
	}
	sort.Slice(es, func(i, j int) bool {
		a, b := es[i].Dependency.String(), es[j].Dependency.String()
		if a != b {
			return a < b
		}
		return es[i].Dependent.String() < es[j].Dependent.String()
	})
	return es
}

// Widenings returns every widening, sorted by origin, then reason, then reach.
func (g *Graph) Widenings() []Widening {
	ws := append([]Widening(nil), g.widenings...)
	sort.SliceStable(ws, func(i, j int) bool {
		if a, b := ws[i].At.String(), ws[j].At.String(); a != b {
			return a < b
		}
		if ws[i].Why != ws[j].Why {
			return ws[i].Why < ws[j].Why
		}
		return ws[i].Into < ws[j].Into
	})
	return ws
}
