package graph

import (
	"fmt"
	"sort"
)

// AddUnitDependency records that dependent depends on dependency. ordering is true when no data
// edge can be reasoned about: an ordering-only declaration, or a dependency whose outputs the
// dependent never reads. A data dependency stays false even if recorded twice as ordering.
func (g *Graph) AddUnitDependency(dependent, dependency string, ordering bool) {
	if g.unitDeps[dependent] == nil {
		g.unitDeps[dependent] = map[string]bool{}
	}
	if prev, ok := g.unitDeps[dependent][dependency]; ok {
		ordering = prev && ordering
	}
	g.unitDeps[dependent][dependency] = ordering
}

// MarkUnitUnreadable records a unit whose configuration could not be read. depsKnown says its
// dependency blocks were still read (and recorded with AddUnitDependency): then it is kept only
// when something it depends on is selected or kept. Otherwise it is always kept.
func (g *Graph) MarkUnitUnreadable(unit string, depsKnown bool) {
	if prev, ok := g.unreadable[unit]; ok {
		depsKnown = prev && depsKnown
	}
	g.unreadable[unit] = depsKnown
}

// UnitDependency is one unit-level dependency. Ordering is true when no data edge can be
// reasoned about (see AddUnitDependency).
type UnitDependency struct {
	Dependent, Dependency string
	Ordering              bool
}

// UnitDependencies returns every unit-level dependency, sorted by dependent then dependency.
func (g *Graph) UnitDependencies() []UnitDependency {
	var ds []UnitDependency
	for d, deps := range g.unitDeps {
		for on, ordering := range deps {
			ds = append(ds, UnitDependency{Dependent: d, Dependency: on, Ordering: ordering})
		}
	}
	sort.Slice(ds, func(i, j int) bool {
		if ds[i].Dependent != ds[j].Dependent {
			return ds[i].Dependent < ds[j].Dependent
		}
		return ds[i].Dependency < ds[j].Dependency
	})
	return ds
}

// Selection is what a change to one unit's outputs means downstream.
type Selection struct {
	Affected []string          // units the changed outputs reach through data edges
	Kept     map[string]string // units that cannot be ruled out -> why
}

// Preview selects the downstream units to plan when the given nodes of unit change. Affected
// units come from data edges. Kept units cannot be ruled out: ordering-only dependents of the
// changed unit or of a selected unit, unreadable units (all of them when their dependencies are
// unknown; otherwise those downstream of a selected or kept unit), and every dependent (data or
// not) of a kept unit, because what a kept unit will do is unknown. Nothing is pruned without a
// reason.
func (g *Graph) Preview(unit string, changed []ID) Selection {
	affected := g.AffectedUnits(unit, changed)
	return Selection{Affected: affected, Kept: g.Kept(append([]string{unit}, affected...))}
}

// Kept is the soundness floor for a set of selected units: every unit that cannot be ruled
// out (see Preview), with the reason. Selected units are never in it.
func (g *Graph) Kept(units []string) map[string]string {
	sel := Selection{Kept: map[string]string{}}
	selected := map[string]bool{}
	for _, u := range units {
		selected[u] = true
	}
	for u, depsKnown := range g.unreadable {
		if !selected[u] && !depsKnown {
			sel.Kept[u] = "unreadable: its dependencies are unknown"
		}
	}
	dependents := map[string][]string{}
	for d, deps := range g.unitDeps {
		for on := range deps {
			dependents[on] = append(dependents[on], d)
		}
	}
	ons := make([]string, 0, len(dependents)) // sorted: the reason text must not depend on map order
	for on := range dependents {
		sort.Strings(dependents[on])
		ons = append(ons, on)
	}
	sort.Strings(ons)
	// A dependency declared as data counts only if some edge leaves the dependency's unit for
	// the dependent's. Reading outputs into a variable the module does not declare leaves
	// none: there is no data edge to reason with, as for an ordering-only dependency.
	crosses := map[[2]string]bool{}
	for from, tos := range g.out {
		for to := range tos {
			if from.Unit != to.Unit {
				crosses[[2]string{from.Unit, to.Unit}] = true
			}
		}
	}
	// Fixed point: ordering-only dependents of selected units; all dependents of kept units.
	for changedSome := true; changedSome; {
		changedSome = false
		for _, on := range ons {
			for _, d := range dependents[on] {
				if selected[d] || sel.Kept[d] != "" {
					continue
				}
				switch {
				case g.unreadable[d] && (selected[on] || sel.Kept[on] != ""):
					sel.Kept[d] = "unreadable, depends on " + on
				case sel.Kept[on] != "":
					sel.Kept[d] = fmt.Sprintf("depends on %s, which is kept", on)
				case selected[on] && g.unitDeps[d][on]:
					sel.Kept[d] = fmt.Sprintf("ordering-only dependency on %s (no data edge to reason with)", on)
				case selected[on] && !crosses[[2]string{on, d}]:
					sel.Kept[d] = fmt.Sprintf("dependency on %s whose outputs reach nothing in this unit (no data edge to reason with)", on)
				default:
					continue
				}
				changedSome = true
			}
		}
	}
	return sel.Kept
}

// Dependents is every unit that depends on one of units, directly or through others, by data
// or ordering, sorted; the given units are not in it. It is what a selection by the dependency
// graph alone would plan: the baseline the preview is measured against.
func (g *Graph) Dependents(units []string) []string {
	dependents := map[string][]string{}
	for d, deps := range g.unitDeps {
		for on := range deps {
			dependents[on] = append(dependents[on], d)
		}
	}
	given, seen := map[string]bool{}, map[string]bool{}
	queue := append([]string{}, units...)
	for _, u := range units {
		given[u] = true
	}
	for len(queue) > 0 {
		u := queue[0]
		queue = queue[1:]
		for _, d := range dependents[u] {
			if !seen[d] {
				seen[d] = true
				queue = append(queue, d)
			}
		}
	}
	var out []string
	for d := range seen {
		if !given[d] {
			out = append(out, d)
		}
	}
	sort.Strings(out)
	return out
}
