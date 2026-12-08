package graph

import (
	"strings"
	"testing"
)

// Preview = units the changed outputs reach (affected) + units that cannot be ruled out (kept):
// ordering-only dependents, unreadable units, and everything downstream of a kept unit.
func TestPreviewKeepsWhatItCannotRuleOut(t *testing.T) {
	g := New()
	out := ID{Unit: "a", Ref: "output.id"}
	g.AddNode(Node{ID: out, Kind: Output})
	varB, resB := ID{Unit: "b", Ref: "var.x"}, ID{Unit: "b", Ref: "aws_x.r"}
	g.AddNode(Node{ID: varB, Kind: Variable})
	g.AddNode(Node{ID: resB, Kind: Resource})
	g.AddEdge(out, varB, UnitInput)
	g.AddEdge(varB, resB, Reference)
	name, varE := ID{Unit: "a", Ref: "output.name"}, ID{Unit: "e", Ref: "var.n"}
	g.AddNode(Node{ID: name, Kind: Output})
	g.AddNode(Node{ID: varE, Kind: Variable})
	g.AddEdge(name, varE, UnitInput)
	g.AddUnitDependency("b", "a", false) // data: b reads a's output
	g.AddUnitDependency("c", "a", true)  // ordering-only on the changed unit
	g.AddUnitDependency("d", "c", false) // data dependent of a kept unit
	g.AddUnitDependency("e", "a", false) // data dependency, but reads nothing that changed
	g.AddUnitDependency("f", "b", true)  // ordering-only on an affected unit
	// Declared as data, but no edge from a reaches g (it reads an output into a variable
	// its module does not declare): no data edge to reason with.
	g.AddUnitDependency("g", "a", false)
	g.MarkUnitUnreadable("u", false)

	p := g.Preview("a", []ID{out})
	if len(p.Affected) != 1 || p.Affected[0] != "b" {
		t.Errorf("affected = %v, want [b]", p.Affected)
	}
	for _, want := range []string{"c", "d", "f", "g", "u"} {
		if p.Kept[want] == "" {
			t.Errorf("%s not kept; kept = %v", want, p.Kept)
		}
	}
	if p.Kept["e"] != "" || p.Kept["b"] != "" {
		t.Errorf("e (unaffected data dependent) or b (affected) kept: %v", p.Kept)
	}
}

// An unreadable unit whose dependency blocks were salvaged is kept only when something it
// depends on is selected or kept; one with unknown dependencies is always kept.
func TestPreviewUnreadableWithKnownDependencies(t *testing.T) {
	g := New()
	out := ID{Unit: "a", Ref: "output.id"}
	g.AddNode(Node{ID: out, Kind: Output})
	g.MarkUnitUnreadable("near", true)
	g.AddUnitDependency("near", "a", true)
	g.MarkUnitUnreadable("far", true)
	g.AddUnitDependency("far", "z", true)
	g.MarkUnitUnreadable("lone", true) // no dependencies at all
	g.MarkUnitUnreadable("after", true)
	g.AddUnitDependency("after", "near", true)
	g.AddUnitDependency("reader", "near", false) // readable data dependent of a kept unit
	g.MarkUnitUnreadable("unknown", false)

	p := g.Preview("a", []ID{out})
	for _, want := range []string{"near", "after", "reader", "unknown"} {
		if p.Kept[want] == "" {
			t.Errorf("%s not kept; kept = %v", want, p.Kept)
		}
	}
	for _, not := range []string{"far", "lone", "z"} {
		if p.Kept[not] != "" {
			t.Errorf("%s kept although nothing it depends on changes: %q", not, p.Kept[not])
		}
	}
	if r := p.Kept["near"]; r != "unreadable, depends on a" {
		t.Errorf("near reason = %q", r)
	}
}

// Kept is the floor on its own, for any set of selected units (blast selects units from a
// git diff, not from one unit's plan).
func TestKeptForASelection(t *testing.T) {
	g := New()
	g.AddUnitDependency("lookup", "queue", true) // ordering-only on a selected unit
	g.AddUnitDependency("after", "lookup", false)
	g.AddUnitDependency("reader", "queue", false) // data dependent: not kept by the floor
	arn, in := ID{Unit: "queue", Ref: "output.arn"}, ID{Unit: "reader", Ref: "var.arn"}
	g.AddNode(Node{ID: arn, Kind: Output})
	g.AddNode(Node{ID: in, Kind: Variable})
	g.AddEdge(arn, in, UnitInput)
	g.MarkUnitUnreadable("broken", false)
	k := g.Kept([]string{"queue", "policy"})
	for _, want := range []string{"lookup", "after", "broken"} {
		if k[want] == "" {
			t.Errorf("%s not kept: %v", want, k)
		}
	}
	if k["reader"] != "" || k["queue"] != "" {
		t.Errorf("reader (data dependent) or queue (selected) kept: %v", k)
	}
}

// A unit with several reasons to be kept gets the same one every run (terragrunt-aws
// organisation printed one of two reasons depending on map order, 2026-12-02).
func TestKeptReasonIsDeterministic(t *testing.T) {
	build := func() *Graph {
		g := New()
		for _, on := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
			g.AddUnitDependency("x", on, true) // x: ordering-only on every one of them
		}
		return g
	}
	first := build().Kept([]string{"a", "b", "c", "d", "e", "f", "g", "h"})["x"]
	for i := 0; i < 50; i++ {
		if got := build().Kept([]string{"a", "b", "c", "d", "e", "f", "g", "h"})["x"]; got != first {
			t.Fatalf("reason changed between runs: %q then %q", first, got)
		}
	}
	if first != "ordering-only dependency on a (no data edge to reason with)" {
		t.Errorf("want the first dependency in sorted order, got %q", first)
	}
}

// Dependents is every unit that depends on the given ones, directly or not, ordering or data:
// the units a dependency-graph selection (Terragrunt run --all with dependents) would plan.
func TestDependents(t *testing.T) {
	g := New()
	g.AddUnitDependency("b", "a", false)
	g.AddUnitDependency("c", "b", true)
	g.AddUnitDependency("d", "c", false)
	g.AddUnitDependency("e", "x", false) // unrelated
	g.AddUnitDependency("a", "d", true)  // a cycle must terminate, and a is not its own dependent
	got := g.Dependents([]string{"a"})
	if strings.Join(got, " ") != "b c d" {
		t.Errorf("Dependents(a) = %v, want [b c d]", got)
	}
	if got := g.Dependents([]string{"e"}); len(got) != 0 {
		t.Errorf("Dependents(e) = %v, want none", got)
	}
}
