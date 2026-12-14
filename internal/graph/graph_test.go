package graph

import (
	"reflect"
	"testing"
)

func id(ref string) ID { return ID{Unit: "u", Ref: ref} }

func build(t *testing.T) *Graph {
	t.Helper()
	g := New()
	for _, r := range []string{"var.a", "local.b", "x.one", "x.two", "x.three", "output.o"} {
		g.AddNode(Node{ID: id(r)})
	}
	g.AddEdge(id("var.a"), id("local.b"), Reference)
	g.AddEdge(id("local.b"), id("x.one"), Reference)
	g.AddEdge(id("x.one"), id("x.two"), ReplaceTriggeredBy)
	g.AddEdge(id("x.two"), id("output.o"), Reference)
	return g
}

func refs(ids []ID) []string {
	var s []string
	for _, i := range ids {
		s = append(s, i.Ref)
	}
	return s
}

func TestBlastFollowsDependents(t *testing.T) {
	got := refs(build(t).Blast([]ID{id("var.a")}))
	want := []string{"local.b", "output.o", "var.a", "x.one", "x.two"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("blast = %v, want %v", got, want)
	}
}

func TestBlastExcludesUnrelated(t *testing.T) {
	for _, r := range refs(build(t).Blast([]ID{id("var.a")})) {
		if r == "x.three" {
			t.Fatal("x.three has no path from var.a but is in the blast")
		}
	}
}

func TestConeFollowsDependencies(t *testing.T) {
	got := refs(build(t).Cone([]ID{id("x.two")}))
	want := []string{"local.b", "var.a", "x.one", "x.two"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("cone = %v, want %v", got, want)
	}
}

func TestUnknownDependencyIsRecordedNotDropped(t *testing.T) {
	g := build(t)
	g.AddEdge(id("nope.missing"), id("x.three"), Reference)
	if got := g.Unresolved()[id("x.three")]; len(got) != 1 {
		t.Fatalf("unresolved = %v, want one entry", got)
	}
}

func TestWidenReachesEveryTargetAndIsReported(t *testing.T) {
	g := build(t)
	g.Widen(id("var.a"), []ID{id("x.three"), id("var.a"), id("ghost.missing")}, "for_each keys unknown")
	blast := refs(g.Blast([]ID{id("var.a")}))
	found := false
	for _, r := range blast {
		found = found || r == "x.three"
	}
	if !found {
		t.Fatalf("widened node not in blast: %v", blast)
	}
	ws := g.WideningsReaching(g.Blast([]ID{id("var.a")}))
	if len(ws) != 1 || ws[0].Into != 1 {
		t.Fatalf("widenings = %+v, want one reaching 1 node", ws)
	}
}

func TestSeedNotInGraphIsIgnored(t *testing.T) {
	if got := build(t).Blast([]ID{id("nope")}); len(got) != 0 {
		t.Fatalf("blast of unknown seed = %v, want empty", got)
	}
}

// An edge recorded for two reasons keeps both, in the same order whichever came first:
// readers record edges while walking attribute maps.
func TestEdgeReasonsDoNotDependOnOrder(t *testing.T) {
	build := func(first, second Reason) []Edge {
		g := New()
		a, b := ID{Unit: "u", Ref: "aws_vpc.a"}, ID{Unit: "u", Ref: "aws_subnet.b"}
		g.AddNode(Node{ID: a, Kind: Resource})
		g.AddNode(Node{ID: b, Kind: Resource})
		g.AddEdge(a, b, first)
		g.AddEdge(a, b, second)
		g.AddEdge(a, b, first)
		return g.Edges()
	}
	x, y := build(Reference, DependsOn), build(DependsOn, Reference)
	if len(x) != 1 || len(y) != 1 {
		t.Fatalf("one edge expected: %v %v", x, y)
	}
	want := []Reason{DependsOn, Reference}
	for _, got := range [][]Reason{x[0].Reasons, y[0].Reasons} {
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Errorf("reasons %v, want %v", got, want)
		}
	}
}
