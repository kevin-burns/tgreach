package graph

import (
	"sort"
	"testing"
)

func graphOf(nodes ...Node) *Graph {
	g := New()
	for _, n := range nodes {
		g.AddNode(n)
	}
	return g
}

func strs(ids []ID) []string {
	var s []string
	for _, id := range ids {
		s = append(s, id.String())
	}
	sort.Strings(s)
	return s
}

func TestChangedComparesContentHashes(t *testing.T) {
	old := graphOf(
		Node{ID: id("aws_a.same"), Kind: Resource, Hash: "1"},
		Node{ID: id("aws_a.edited"), Kind: Resource, Hash: "2"},
		Node{ID: id("aws_a.gone"), Kind: Resource, Hash: "3"},
	)
	new := graphOf(
		Node{ID: id("aws_a.same"), Kind: Resource, Hash: "1"},
		Node{ID: id("aws_a.edited"), Kind: Resource, Hash: "2b"},
		Node{ID: id("aws_a.added"), Kind: Resource, Hash: "4"},
	)
	c := Changed(old, new)
	if got := strs(c.Seeds); len(got) != 2 || got[0] != "u:aws_a.added" || got[1] != "u:aws_a.edited" {
		t.Errorf("seeds = %v", got)
	}
	if got := strs(c.Removed); len(got) != 1 || got[0] != "u:aws_a.gone" {
		t.Errorf("removed = %v", got)
	}
}

// A changed module call (source or version bump) can change everything inside the module.
func TestChangedModuleCallSeedsEverythingInside(t *testing.T) {
	call := ID{Unit: "u", Ref: "module.net"}
	inside := ID{Unit: "u", Module: "module.net", Ref: "aws_vpc.this"}
	nested := ID{Unit: "u", Module: "module.net.module.sub", Ref: "aws_subnet.a"}
	other := ID{Unit: "u", Module: "module.network2", Ref: "aws_vpc.this"}
	old := graphOf(Node{ID: call, Kind: ModuleCall, Hash: "v1"}, Node{ID: inside, Kind: Resource, Hash: "x"},
		Node{ID: nested, Kind: Resource, Hash: "y"}, Node{ID: other, Kind: Resource, Hash: "z"})
	new := graphOf(Node{ID: call, Kind: ModuleCall, Hash: "v2"}, Node{ID: inside, Kind: Resource, Hash: "x"},
		Node{ID: nested, Kind: Resource, Hash: "y"}, Node{ID: other, Kind: Resource, Hash: "z"})
	got := strs(Changed(old, new).Seeds)
	want := []string{"u:module.net", "u:module.net.aws_vpc.this", "u:module.net.module.sub.aws_subnet.a"}
	if len(got) != len(want) {
		t.Fatalf("seeds = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("seeds = %v, want %v", got, want)
		}
	}
}

// A node without a hash (an adapter that does not compute one) is always seeded: unknown
// content is treated as changed, never as unchanged.
func TestChangedUnhashedNodeIsSeeded(t *testing.T) {
	old := graphOf(Node{ID: id("aws_a.x"), Kind: Resource})
	new := graphOf(Node{ID: id("aws_a.x"), Kind: Resource})
	if got := strs(Changed(old, new).Seeds); len(got) != 1 {
		t.Errorf("unhashed node not seeded: %v", got)
	}
}

func TestAffectedUnits(t *testing.T) {
	g := New()
	add := func(id ID, k Kind) { g.AddNode(Node{ID: id, Kind: k}) }
	out := ID{Unit: "a", Ref: "output.id"}
	varB := ID{Unit: "b", Ref: "var.x"}
	resB := ID{Unit: "b", Ref: "aws_x.r"}
	varC := ID{Unit: "c", Ref: "var.unused"} // reached, but nothing in c uses it
	passD := ID{Unit: "d", Ref: "output.passthrough"}
	varD := ID{Unit: "d", Ref: "var.y"}
	for _, id := range []ID{out, varB, varC, varD} {
		add(id, Variable)
	}
	add(out, Output)
	add(resB, Resource)
	add(passD, Output)
	g.AddEdge(out, varB, UnitInput)
	g.AddEdge(varB, resB, Reference)
	g.AddEdge(out, varC, UnitInput)
	g.AddEdge(out, varD, UnitInput)
	g.AddEdge(varD, passD, Reference)
	got := g.AffectedUnits("a", []ID{out})
	if len(got) != 2 || got[0] != "b" || got[1] != "d" {
		t.Errorf("affected = %v, want [b d] (c only receives an unused variable)", got)
	}
}
