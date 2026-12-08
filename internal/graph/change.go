package graph

import (
	"sort"
	"strings"
)

// Change is what differs between two graphs of the same configuration: the nodes to seed a
// blast with (in the new graph) and the nodes that no longer exist (in the old graph).
type Change struct {
	Seeds   []ID
	Removed []ID
}

// Changed compares old and new by node content hash. Added and edited nodes are seeds; a
// node with no hash on either side counts as edited (unknown is never "unchanged"). An
// edited module call (its source or version may have moved) seeds every node inside the
// module, nested modules included.
func Changed(old, new *Graph) Change {
	seed := map[ID]bool{}
	var calls []ID
	for id, n := range new.nodes {
		o, ok := old.nodes[id]
		if ok && n.Hash != "" && n.Hash == o.Hash {
			continue
		}
		seed[id] = true
		if ok && n.Kind == ModuleCall {
			calls = append(calls, id)
		}
	}
	for _, c := range calls {
		child := c.Ref
		if c.Module != "" {
			child = c.Module + "." + c.Ref
		}
		for id := range new.nodes {
			if id.Unit == c.Unit && (id.Module == child || strings.HasPrefix(id.Module, child+".")) {
				seed[id] = true
			}
		}
	}
	var ch Change
	for id := range seed {
		ch.Seeds = append(ch.Seeds, id)
	}
	for id := range old.nodes {
		if _, ok := new.nodes[id]; !ok {
			ch.Removed = append(ch.Removed, id)
		}
	}
	less := func(s []ID) func(i, j int) bool { return func(i, j int) bool { return s[i].String() < s[j].String() } }
	sort.Slice(ch.Seeds, less(ch.Seeds))
	sort.Slice(ch.Removed, less(ch.Removed))
	return ch
}

// AffectedUnits returns the units other than unit that changes to the given nodes reach: a unit
// counts when a resource, data source or root output in it is reached (a changed root output
// alone makes a plan non-empty).
func (g *Graph) AffectedUnits(unit string, changed []ID) []string {
	units := map[string]bool{}
	for _, id := range g.Blast(changed) {
		if id.Unit == unit {
			continue
		}
		if n := g.nodes[id]; n.Kind == Resource || n.Kind == Data || (n.Kind == Output && id.Module == "") {
			units[id.Unit] = true
		}
	}
	out := make([]string, 0, len(units))
	for u := range units {
		out = append(out, u)
	}
	sort.Strings(out)
	return out
}
