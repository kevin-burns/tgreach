package hclread

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

func load(t *testing.T) (*graph.Graph, Result) {
	t.Helper()
	g := graph.New()
	r, err := LoadModule(g, "u", "testdata/root", nil)
	if err != nil {
		t.Fatal(err)
	}
	return g, r
}

func blastOf(g *graph.Graph, seed string) map[string]bool {
	m := map[string]bool{}
	for _, id := range g.Blast([]graph.ID{{Unit: "u", Ref: seed}}) {
		m[id.String()] = true
	}
	return m
}

// Each case is one edge class the plan-JSON graph missed or could miss.
func TestEdgeClasses(t *testing.T) {
	g, _ := load(t)
	cases := []struct {
		name, seed, mustReach string
	}{
		{"locals chain", "var.a", "u:aws_thing.from_local"},
		{"replace_triggered_by", "var.a", "u:aws_thing.triggered"},
		{"provider config", "var.team", "u:aws_sg.dyn"}, // only via provider.aws default_tags
		{"dynamic block for_each", "var.ports", "u:aws_sg.dyn"},
		{"module input", "var.single", "u:module.single.aws_thing.inner"},
		{"module for_each widens whole module", "var.names", "u:module.kids.aws_thing.constant"},
		{"module output via for expression", "var.names", "u:aws_thing.uses_kids"},
		{"opaque remote module passes through", "var.a", "u:aws_thing.uses_remote"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !blastOf(g, c.seed)[c.mustReach] {
				t.Errorf("blast(%s) does not reach %s", c.seed, c.mustReach)
			}
		})
	}
}

func TestPrecision(t *testing.T) {
	g, _ := load(t)
	b := blastOf(g, "var.ports")
	for _, notIn := range []string{"u:aws_thing.unrelated", "u:aws_thing.from_local"} {
		if b[notIn] {
			t.Errorf("blast(var.ports) reaches %s, which does not depend on it", notIn)
		}
	}
	if blastOf(g, "var.single")["u:module.single.aws_thing.constant"] {
		t.Error("module input without for_each widened over the whole module")
	}
	if blastOf(g, "var.a")["u:aws_sg.dyn"] {
		t.Error("var.a reaches aws_sg.dyn: only var.team (provider) and var.ports should")
	}
	if b["u:aws_thing.ingress"] {
		t.Error("dynamic iterator 'ingress' resolved as a resource")
	}
}

func TestMovedRecorded(t *testing.T) {
	_, r := load(t)
	if len(r.Moved) != 1 || r.Moved[0].From != "aws_thing.old" || r.Moved[0].To != "aws_thing.from_local" {
		t.Fatalf("moved = %+v", r.Moved)
	}
}

func TestDynamicIteratorNotUnresolved(t *testing.T) {
	g, _ := load(t)
	for _, refs := range g.Unresolved() {
		for _, r := range refs {
			if r == "u:ingress.value" {
				t.Fatal("dynamic iterator recorded as an unresolved reference")
			}
		}
	}
}

func TestRemovedBlockIsSeedable(t *testing.T) {
	g, _ := load(t)
	if !g.Has(graph.ID{Unit: "u", Ref: "aws_thing.gone"}) {
		t.Fatal("resource named by a removed block has no node, so it cannot be seeded")
	}
}

// After `terraform init`, remote modules sit under .terraform/modules and modules.json maps
// each module path ("net", "net.sub") to its directory. Those modules are read like local
// ones; a call missing from the manifest stays one opaque node.
//
// The fixture keeps .terraform as dot-terraform: a `find . -name .terraform -exec rm -rf`
// cleanup run over ~/Developer deleted it twice (2026-12-01, 2026-12-02). The test copies it
// into a temp directory under its real name.
func TestInstalledRemoteModules(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/installed")); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(dir, "dot-terraform"), filepath.Join(dir, ".terraform")); err != nil {
		t.Fatal(err)
	}
	g := graph.New()
	if _, err := LoadModule(g, "u", dir, nil); err != nil {
		t.Fatal(err)
	}
	reach := func(seed string) map[string]bool {
		m := map[string]bool{}
		for _, id := range g.Blast([]graph.ID{{Unit: "u", Ref: seed}}) {
			m[id.String()] = true
		}
		return m
	}
	b := reach("var.cidr")
	for _, must := range []string{
		"u:module.net.aws_vpc.this",
		"u:module.net.module.sub.aws_subnet.this", // remote inside remote, key "net.sub"
		"u:module.net.module.loc.aws_route.this",  // local inside remote
		"u:aws_thing.uses_net",
	} {
		if !b[must] {
			t.Errorf("blast(var.cidr) does not reach %s", must)
		}
	}
	if b["u:module.net.aws_thing.constant"] {
		t.Error("resolved remote module widened: constant resource reached")
	}
	if !reach("var.other")["u:aws_thing.uses_missing"] {
		t.Error("module absent from the manifest must stay opaque and pass through")
	}
}

// depends_on = [module.x] orders after every resource in x, not only after its outputs
// (found by Oracle A on terraform-aws-eks: aws_eks_addon.this depends_on the node-group modules).
func TestDependsOnWholeModule(t *testing.T) {
	g, _ := load(t)
	seed := graph.ID{Unit: "u", Module: "module.single", Ref: "aws_thing.constant"}
	for _, id := range g.Blast([]graph.ID{seed}) {
		if id.String() == "u:aws_thing.after_single" {
			return
		}
	}
	t.Error("a resource inside module.single does not reach a resource that depends_on module.single")
}

// provider = aws.east is a meta-argument naming a provider configuration, not a reference to
// a resource "aws.east" (found as noise in a real-world corpus).
func TestProviderMetaArgumentIsNotAReference(t *testing.T) {
	g, _ := load(t)
	if !blastOf(g, "var.region_east")["u:aws_thing.in_east"] {
		t.Error("aliased provider config does not reach its resource")
	}
	for id, refs := range g.Unresolved() {
		for _, r := range refs {
			if r == "u:aws.east" {
				t.Fatalf("%s: provider meta-argument recorded as an unresolved reference", id)
			}
		}
	}
}

// A local module whose directory does not exist (seen in a real-world repository) must not
// fail the root: it becomes one opaque node, and it is reported.
func TestMissingLocalModuleIsOpaqueAndReported(t *testing.T) {
	g, r := load(t)
	if !blastOf(g, "var.a")["u:aws_thing.uses_ghost"] {
		t.Error("missing local module does not pass through as an opaque node")
	}
	if len(r.Missing) != 1 || r.Missing[0] != "module.ghost: ../does-not-exist" {
		t.Errorf("missing = %v", r.Missing)
	}
}

// Terraform (verified on 1.15.8 with terraform graph): a reference to a whole module or module
// instance depends on EVERY resource in it (the module's close node); module.x.out and
// module.x[k].out depend only on that output. Found by Oracle A on AVM hub networking.
func TestWholeModuleReferences(t *testing.T) {
	g := graph.New()
	if _, err := LoadModule(g, "u", "testdata/modref", nil); err != nil {
		t.Fatal(err)
	}
	reach := func(mod, ref string) map[string]bool {
		m := map[string]bool{}
		for _, id := range g.Blast([]graph.ID{{Unit: "u", Module: mod, Ref: ref}}) {
			m[id.String()] = true
		}
		return m
	}
	lockMany := reach("module.many", "aws_thing.lock")
	for _, must := range []string{"u:aws_thing.uses_whole_instance", "u:aws_thing.uses_for_whole"} {
		if !lockMany[must] {
			t.Errorf("whole-module reference: lock does not reach %s", must)
		}
	}
	if !reach("module.single", "aws_thing.lock")["u:aws_thing.uses_whole_single"] {
		t.Error("whole-module reference (no for_each): lock does not reach uses_whole_single")
	}
	if lockMany["u:aws_thing.uses_index_attr"] || reach("module.single", "aws_thing.lock")["u:aws_thing.uses_output"] {
		t.Error("output-level reference widened to the whole module")
	}
	if reach("module.many", "aws_thing.other")["u:aws_thing.uses_index_attr"] {
		t.Error("precision: module.many[\"a\"].id reaches from output 'other' (index stopped the address)")
	}
	if !reach("module.many", "aws_thing.main")["u:aws_thing.uses_index_attr"] {
		t.Error("module.many[\"a\"].id not wired to output id")
	}
}

// `resource.<type>.<name>` is an explicit resource reference (Terraform accepts it; found in
// AVM route table 0.3.1: value = resource.azurerm_route_table.this.id).
func TestExplicitResourcePrefix(t *testing.T) {
	g, _ := load(t)
	if !blastOf(g, "var.a")["u:aws_thing.explicit_prefix"] {
		t.Error("resource.aws_thing.from_local.id not resolved to aws_thing.from_local")
	}
}

// Content hashes: comments and formatting do not count as a change; edits do.
func TestContentHashes(t *testing.T) {
	load := func(dir string) *graph.Graph {
		g := graph.New()
		if _, err := LoadModule(g, "u", dir, nil); err != nil {
			t.Fatal(err)
		}
		return g
	}
	a, b, c := load("testdata/hash/a"), load("testdata/hash/b"), load("testdata/hash/c")
	if ch := graph.Changed(a, b); len(ch.Seeds) != 0 {
		t.Errorf("comment/format-only change seeded %v", ch.Seeds)
	}
	got := map[string]bool{}
	for _, id := range graph.Changed(a, c).Seeds {
		got[id.String()] = true
	}
	if len(got) != 2 || !got["u:aws_thing.two"] || !got["u:local.l"] {
		t.Errorf("seeds = %v, want aws_thing.two and local.l", got)
	}
}

// module "m" { providers = { aws = aws.remote } } passes the aliased configuration into the
// child, and on to the child's own children (found by the plan-type oracle on an EKS example).
func TestModuleProvidersMap(t *testing.T) {
	g := graph.New()
	if _, err := LoadModule(g, "u", "testdata/providers", nil); err != nil {
		t.Fatal(err)
	}
	remote := blastOf(g, "var.r2")
	for _, want := range []string{"u:module.m.aws_thing.x", "u:module.m.module.deep.aws_thing.y"} {
		if !remote[want] {
			t.Errorf("the aws.remote configuration passed with providers = {} does not reach %s", want)
		}
	}
	if !blastOf(g, "var.r1")["u:module.n.aws_thing.z"] {
		t.Error("the default configuration no longer reaches a child that inherits it")
	}
}

// .tf.json (and OpenTofu .tofu) files are not parsed. They must not be dropped silently: the
// module gets one opaque node that everything in it feeds and that reaches everything in it,
// hashed over the files so an edit is seeded, and the files are reported (found by the
// plan-type oracle: an AVM module defines locals in locals.geo.codes.tf.json).
func TestUnreadConfigFilesAreOpaque(t *testing.T) {
	g := graph.New()
	r, err := LoadModule(g, "u", "testdata/jsonmod", nil)
	if err != nil {
		t.Fatal(err)
	}
	b := map[string]bool{}
	for _, id := range g.Blast([]graph.ID{{Unit: "u", Module: "module.child", Ref: "var.in"}}) {
		b[id.String()] = true
	}
	if !b["u:module.child.aws_thing.a"] || !b["u:aws_thing.top"] {
		t.Errorf("var.in -> local in .tf.json -> aws_thing.a not followed: %v", b)
	}
	n, ok := g.Node(graph.ID{Unit: "u", Module: "module.child", Ref: UnreadConfig})
	if !ok || n.Hash == "" {
		t.Fatalf("no hashed opaque node for the unread file: %+v", n)
	}
	found := false
	for _, m := range r.Missing {
		found = found || m == "module.child: locals.tf.json not read (JSON or OpenTofu syntax); one opaque node"
	}
	if !found {
		t.Errorf("unread file not reported: %v", r.Missing)
	}
	// An edit to the file changes the node's hash (so diff-to-seed seeds it).
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/jsonmod")); err != nil {
		t.Fatal(err)
	}
	hashOf := func() string {
		g := graph.New()
		if _, err := LoadModule(g, "u", dir, nil); err != nil {
			t.Fatal(err)
		}
		n, _ := g.Node(graph.ID{Unit: "u", Module: "module.child", Ref: UnreadConfig})
		return n.Hash
	}
	before := hashOf()
	p := filepath.Join(dir, "child", "locals.tf.json")
	if err := os.WriteFile(p, []byte(`{ "locals": { "from_json": "${var.in}-y" } }`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if hashOf() == before {
		t.Error("editing the .tf.json file does not change the opaque node's hash")
	}
}
