package tgread

import (
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// Shapes found in real repos (Oracle C, 2026-11-26): computed include paths and sources,
// exposed includes, dependencies reached through read_terragrunt_config, unreadable units.
func loadTG2(t *testing.T) (*graph.Graph, Result) {
	t.Helper()
	g := graph.New()
	res, err := Load(g, "testdata/tg2/live")
	if err != nil {
		t.Fatal(err)
	}
	return g, res
}

func reaches(g *graph.Graph, from graph.ID, to string) bool {
	for _, id := range g.Blast([]graph.ID{from}) {
		if id.String() == to {
			return true
		}
	}
	return false
}

func TestComputedIncludeAndSource(t *testing.T) {
	g, _ := loadTG2(t)
	if !g.Has(graph.ID{Unit: "env/vpc", Ref: "aws_vpc.this"}) {
		t.Fatal("computed terraform.source not followed: env/vpc has no module nodes")
	}
	if !g.Has(graph.ID{Unit: "env/app", Ref: "aws_instance.app"}) {
		t.Fatal("source declared in a computed-path include not followed: env/app has no module nodes")
	}
}

func TestEdgesThroughIncludesAndReads(t *testing.T) {
	g, _ := loadTG2(t)
	vpc := graph.ID{Unit: "env/vpc", Ref: "aws_vpc.this"}
	sub := graph.ID{Unit: "env/vpc", Ref: "aws_subnet.a"}
	cases := []struct {
		name, to string
		from     graph.ID
	}{
		{"dependency declared in an include, computed config_path", "env/app:aws_security_group.app", vpc},
		{"include.NAME.dependency", "env/app:aws_instance.app", sub},
		{"read_terragrunt_config dependency", "env/app:aws_elasticache_subnet_group.c", sub},
		{"include.NAME.inputs", "env/app:aws_thing.named", vpc},
	}
	for _, c := range cases {
		if !reaches(g, c.from, c.to) {
			t.Errorf("%s: %s does not reach %s", c.name, c.from, c.to)
		}
	}
	if reaches(g, sub, "env/app:aws_security_group.app") {
		t.Error("precision: subnet reaches the security group, which only takes vpc_id")
	}
}

func TestUnreadableUnitsAreReportedAndReachDependents(t *testing.T) {
	g, res := loadTG2(t)
	failed := map[string]bool{}
	for _, f := range res.Failed {
		failed[f.Unit] = true
	}
	for _, u := range []string{"env/broken", "env/unknown-include"} {
		if !failed[u] {
			t.Errorf("%s should be reported as failed, got %+v", u, res.Failed)
		}
	}
	if !reaches(g, graph.ID{Unit: "env/broken", Ref: Unreadable}, "env/after-broken:aws_security_group.app") {
		t.Error("dependent of an unreadable unit is not reached from its unreadable node")
	}
	if !g.Has(graph.ID{Unit: "env/app", Ref: "aws_instance.app"}) {
		t.Error("other units must still load when one fails")
	}
}

// generate contents are evaluated statically; when they cannot be, the unit is unreadable
// rather than silently missing the generated file.
func TestGenerateContents(t *testing.T) {
	g, res := loadTG2(t)
	if !reaches(g, graph.ID{Unit: "env/gen", Ref: "aws_vpc.this"}, "env/gen:aws_thing.gen") {
		t.Error("interpolated generate contents not read")
	}
	for _, f := range res.Failed {
		if f.Unit == "env/gen-bad" {
			return
		}
	}
	t.Errorf("env/gen-bad should be unreadable, failed = %+v", res.Failed)
}

// generate contents = file("./x") in root.hcl resolves against root.hcl's directory.
func TestGenerateFromFile(t *testing.T) {
	g, _ := loadTG2(t)
	if !g.Has(graph.ID{Unit: "env/vpc", Ref: "aws_thing.from_file"}) {
		t.Error("generate contents = file(...) in an included file not read")
	}
}

// Dependency outputs inside generated Terraform: the structure is read with placeholders and
// the output reaches what the generated file declares; a placeholder that decides structure
// makes the unit unreadable.
func TestGenerateWithUnknowns(t *testing.T) {
	g, res := loadTG2(t)
	if !reaches(g, graph.ID{Unit: "env/vpc", Ref: "aws_vpc.this"}, "env/gen-dep:aws_ssm_parameter.cfg") {
		t.Error("dependency output in generate contents does not reach the generated resource")
	}
	if reaches(g, graph.ID{Unit: "env/vpc", Ref: "aws_vpc.this"}, "env/gen-dep:aws_vpc.this") {
		t.Error("precision: generated-file refs widened beyond the generated file")
	}
	for _, f := range res.Failed {
		if f.Unit == "env/gen-cond" {
			return
		}
	}
	t.Errorf("env/gen-cond: unknown value deciding structure must be unreadable, failed = %+v", res.Failed)
}

// A local that exists but is not static must not let try() take its fallback path.
func TestTryDoesNotFallBackOverUnknownLocal(t *testing.T) {
	_, res := loadTG2(t)
	for _, f := range res.Failed {
		if f.Unit == "env/try-local" {
			return
		}
	}
	t.Errorf("env/try-local resolved config_path through try()'s fallback; failed = %+v", res.Failed)
}

// Paths and locals may read an included file's locals: include.root.locals.x.
func TestIncludeLocalsInPaths(t *testing.T) {
	g, res := loadTG2(t)
	if !g.Has(graph.ID{Unit: "env/inc-src", Ref: "aws_vpc.this"}) {
		t.Errorf("source via include.root.locals not resolved; failed = %+v", res.Failed)
	}
}

// get_parent_terragrunt_dir("label") is the directory of that include (Terragrunt docs,
// hcl/functions/get_parent_terragrunt_dir); found in blind corpus #3.
func TestGetParentTerragruntDirWithLabel(t *testing.T) {
	g, res := loadTG2(t)
	for _, f := range res.Failed {
		if f.Unit == "env/parent-dir" {
			t.Fatalf("unreadable: %v", f.Err)
		}
	}
	if !reaches(g, graph.ID{Unit: "env/vpc", Ref: "aws_subnet.a"}, "env/parent-dir:aws_elasticache_subnet_group.c") {
		t.Error("config_path built from get_parent_terragrunt_dir(\"root\") not resolved")
	}
}

// Dependency outputs reach a unit's run through channels other than inputs: env_vars
// (TF_VAR_x), -var arguments, generated .tfvars (found by the independent review, 2026-11-26).
// Each must reach the unit's variables (widened, reported), never be dropped. Unit c reads the
// dependency only for ordering and must not be reached (precision control).
func TestNonInputChannelsAreWidenedNotDropped(t *testing.T) {
	g := graph.New()
	if _, err := Load(g, "testdata/chan/live"); err != nil {
		t.Fatal(err)
	}
	b := map[string]bool{}
	for _, id := range g.Blast([]graph.ID{{Unit: "a", Ref: "output.id"}}) {
		b[id.String()] = true
	}
	for _, u := range []string{"b", "e", "g"} {
		if !b[u+":terraform_data.r"] {
			t.Errorf("dependency output reaching %s outside inputs was dropped", u)
		}
	}
	if b["c:terraform_data.r"] {
		t.Error("precision: unit c (static input, dependency unused) reached")
	}
	if len(g.WideningsReaching([]graph.ID{{Unit: "b", Ref: "var.x"}})) == 0 && len(g.WideningsReaching(g.Blast([]graph.ID{{Unit: "a", Ref: "output.id"}}))) == 0 {
		t.Error("widening not recorded")
	}
}

// dependency { expansion { for_each } } (Terragrunt docs, hcl/blocks/expansion): one
// dependency per element. dependency.x["k"] is that instance; a whole reference (a for over
// dependency.x) is every instance. An empty expansion is no dependency at all.
func TestDependencyExpansion(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/depexp/live")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %v", res.Failed)
	}
	reach := func(unit string) map[string]bool {
		m := map[string]bool{}
		for _, id := range g.Blast([]graph.ID{{Unit: unit, Ref: "output.id"}}) {
			m[id.String()] = true
		}
		return m
	}
	a, b := reach("vpc-a"), reach("vpc-b")
	if !a["app:terraform_data.ids"] || !a["app:terraform_data.one"] {
		t.Errorf("vpc-a does not reach both consumers: %v", a)
	}
	if !b["app:terraform_data.ids"] {
		t.Errorf("vpc-b does not reach the for over every instance: %v", b)
	}
	if b["app:terraform_data.one"] {
		t.Error(`vpc-b reaches dependency.vpcs["a"]`)
	}
	p := g.Preview("vpc-b", []graph.ID{{Unit: "vpc-b", Ref: "output.id"}})
	if len(p.Affected) != 2 || len(p.Kept) != 0 {
		t.Errorf("preview from vpc-b = %+v, want app and app2 affected, nothing kept", p)
	}
	// app reads vpc-a's outputs, so the dependency is data, never ordering-only. (The for over
	// the whole dependency.vpcs reaches every output of every instance, so app is affected:
	// conservative, as for dependency.x without .outputs.)
	// app2 depends on both instances but reads only ["b"]: no output of vpc-a reaches it, so
	// for a vpc-a change it is kept, as a dependency whose outputs are never read is (no data
	// edge to reason with). Changed 2026-11-30; it was neither selected nor kept before.
	p = g.Preview("vpc-a", []graph.ID{{Unit: "vpc-a", Ref: "output.id"}})
	if len(p.Affected) != 1 || p.Affected[0] != "app" || p.Kept["app2"] == "" || len(p.Kept) != 1 {
		t.Errorf("preview from vpc-a = %+v, want app affected, app2 kept", p)
	}
	if p := g.Preview("vpc-a", []graph.ID{{Unit: "vpc-a", Ref: "output.name"}}); p.Kept["app"] != "" {
		t.Errorf("preview from vpc-a output.name kept app %v: an expanded dependency read as data was treated as ordering-only", p.Kept)
	}
	for id := range g.Unresolved() {
		t.Errorf("unresolved reference at %s (empty expansion should resolve to nothing)", id)
	}
}

// get_env inside generated Terraform (first contact with a public estate: every unit had
// region = "${get_env("TG_REGION", ...)}" in a generated provider block and was unreadable).
// A value is read with a placeholder; get_env deciding the structure stays unreadable.
func TestGenerateWithGetEnv(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/genenv/live")
	if err != nil {
		t.Fatal(err)
	}
	failed := map[string]bool{}
	for _, f := range res.Failed {
		failed[f.Unit] = true
	}
	if failed["ok"] || !g.Has(graph.ID{Unit: "ok", Ref: "terraform_data.region"}) {
		t.Errorf("get_env value in generate contents not read: failed %v", res.Failed)
	}
	if !failed["cond"] {
		t.Errorf("get_env deciding the generated structure must be unreadable: failed %v", res.Failed)
	}
}

// path_relative_to_include / path_relative_from_include, checked against terragrunt render
// 1.2.3: live/a -> source ../../mods//live/a; live/x/b (two includes, labelled) ->
// ../../../mods//live/x/b and name "live-x-b".
func TestPathRelativeInclude(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/relinc/live")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) > 0 {
		t.Fatalf("unreadable: %v", res.Failed)
	}
	for _, id := range []graph.ID{
		{Unit: "a", Ref: "terraform_data.a"},
		{Unit: "a", Ref: "terraform_data.from_block"},
		{Unit: "x/b", Ref: "terraform_data.b"},
		{Unit: "x/b", Ref: "terraform_data.from_block"},
		{Unit: "c", Ref: "terraform_data.c"},
	} {
		if !g.Has(id) {
			t.Errorf("missing %v", id)
		}
	}
}

// Two dependency blocks with one label (seen on first contact with a public estate).
// Terragrunt 1.2.3 warns; references use the last block. Its DAG keeps the shadowed path
// without an include and drops it with one, so tgreach keeps it as ordering-only: a
// change to a keeps c, a change to b's output reaches c through the reference.
func TestDuplicateDependencyLabel(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/duplabel/live")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %v", res.Failed)
	}
	if p := g.Preview("b", []graph.ID{{Unit: "b", Ref: "output.id"}}); len(p.Affected) != 1 || p.Affected[0] != "c" {
		t.Errorf("preview from b = %+v, want c affected", p)
	}
	if p := g.Preview("a", []graph.ID{{Unit: "a", Ref: "output.id"}}); p.Kept["c"] == "" {
		t.Errorf("preview from a = %+v: the shadowed dependency was dropped", p)
	}
}
