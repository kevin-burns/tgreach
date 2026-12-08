package tgread

import (
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// A stack file whose units come from a remote catalog, mapped to a local clone with
// --source-map, as Terragrunt's own --source-map does. Units are named by their generated
// directory: env/.terragrunt-stack/<path>.
func TestStackUnits(t *testing.T) {
	g := graph.New()
	opts := Options{SourceMap: map[string]string{"github.com/acme/catalog": "testdata/stack/catalog"}}
	res, err := LoadWith(g, "testdata/stack/live", opts)
	if err != nil {
		t.Fatal(err)
	}
	const db, app = "env/.terragrunt-stack/db", "env/.terragrunt-stack/service/app"
	if len(res.Units) != 2 || res.Units[0] != db || res.Units[1] != app {
		t.Fatalf("units = %v", res.Units)
	}
	reach := func(seed graph.ID) map[string]bool {
		if !g.Has(seed) {
			t.Fatalf("seed %s not in graph", seed)
		}
		m := map[string]bool{}
		for _, id := range g.Blast([]graph.ID{seed}) {
			m[id.String()] = true
		}
		return m
	}
	// stack local -> values -> inputs -> both units
	b := reach(graph.ID{Unit: "env", Module: "stack", Ref: "local.name"})
	for _, must := range []string{db + ":aws_dynamodb_table.this", app + ":aws_lambda_function.this"} {
		if !b[must] {
			t.Errorf("blast(stack local.name) does not reach %s", must)
		}
	}
	// autoinclude dependency via unit.db.path; autoinclude inputs win over the template's
	if !reach(graph.ID{Unit: db, Ref: "aws_dynamodb_table.this"})[app+":aws_lambda_function.this"] {
		t.Error("db table does not reach app lambda through the autoinclude dependency")
	}
	if reach(graph.ID{Unit: db, Ref: "aws_thing.constant"})[app+":aws_lambda_function.this"] {
		t.Error("precision: db's unrelated resource reaches app")
	}
}

// A stack block whose source is missing is reported as a failed unit; loading does not abort.
func TestBrokenNestedStackIsReported(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/nested-stack", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || res.Failed[0].Unit != ".terragrunt-stack/x" {
		t.Fatalf("failed = %+v", res.Failed)
	}
}

// Parent stack local -> nested stack values -> unit values -> Terragrunt local -> input.
func TestNestedStackValues(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack2/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %+v", res.Failed)
	}
	const db = ".terragrunt-stack/dev/.terragrunt-stack/db"
	from := graph.ID{Unit: ".", Module: "stack", Ref: "local.name"}
	if !g.Has(from) {
		t.Fatalf("no node %s", from)
	}
	for _, id := range g.Blast([]graph.ID{from}) {
		if id.String() == db+":aws_dynamodb_table.this" {
			return
		}
	}
	t.Errorf("parent stack local does not reach %s:aws_dynamodb_table.this", db)
}

// values = merge(...) has no static keys: every reference in it reaches every values.x.
func TestStackValuesNotObjectLiteral(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack3/live", Options{})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("err %v failed %+v", err, res.Failed)
	}
	for _, id := range g.Blast([]graph.ID{{Unit: ".", Module: "stack", Ref: "local.base"}}) {
		if id.String() == ".terragrunt-stack/db:aws_dynamodb_table.this" {
			return
		}
	}
	t.Error("stack local inside merge()d values does not reach the unit")
}

// A no_dot_terragrunt_stack unit already generated on disk is read once, from the stack.
func TestGeneratedStackUnitNotDoubleRead(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack4/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Units) != 1 || res.Units[0] != "db" || len(res.Failed) != 0 {
		t.Fatalf("units %v failed %+v", res.Units, res.Failed)
	}
	if !g.Has(graph.ID{Unit: "db", Module: "terragrunt", Ref: "values.name"}) {
		t.Error("db was read as a plain unit, not from the stack (no values node)")
	}
}

// stack generate copies a nested stack's whole source directory (root.hcl included) to the
// generated location; find_in_parent_folders must see it there before anything is generated.
func TestNestedStackSourceDirIsOverlaid(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack5/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %+v", res.Failed)
	}
	if !g.Has(graph.ID{Unit: "dev/.terragrunt-stack/db", Ref: "aws_dynamodb_table.this"}) {
		t.Errorf("units: %v", res.Units)
	}
}

// values.x feeds paths; an unknown value must not let try() take its fallback; a dependency
// with enabled = false is ignored.
func TestStackValuesInPaths(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack6/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	failed := map[string]bool{}
	for _, f := range res.Failed {
		failed[f.Unit] = true
	}
	if !failed[".terragrunt-stack/app-unknown"] {
		t.Errorf("config_path from an unknown value must fail loudly, failed = %+v", res.Failed)
	}
	if failed[".terragrunt-stack/app"] {
		t.Fatalf("app failed: %+v", res.Failed)
	}
	from := graph.ID{Unit: ".terragrunt-stack/net", Ref: "aws_dynamodb_table.this"}
	ok := false
	for _, id := range g.Blast([]graph.ID{from}) {
		ok = ok || id.String() == ".terragrunt-stack/app:aws_lambda_function.this"
	}
	if !ok {
		t.Error("config_path = try(values.db_path, ...) not resolved through values")
	}
	if len(g.Unresolved()) != 0 {
		t.Errorf("disabled dependency left references: %v", g.Unresolved())
	}
}

// unit.X.path in values, and autoinclude bodies evaluated in the stack's scope.
func TestStackPathsAndAutoincludeScope(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack7/live", Options{SourceMap: map[string]string{"github.com/acme/catalog": "testdata/stack7/catalog"}})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("err %v failed %+v", err, res.Failed)
	}
	reach := func(from graph.ID, to string) bool {
		for _, id := range g.Blast([]graph.ID{from}) {
			if id.String() == to {
				return true
			}
		}
		return false
	}
	db := graph.ID{Unit: ".terragrunt-stack/db", Ref: "aws_dynamodb_table.this"}
	if !reach(db, ".terragrunt-stack/app:aws_lambda_function.this") {
		t.Error("config_path = values.db_path with db_path = unit.db.path not resolved")
	}
	if !reach(db, ".terragrunt-stack/app-ai:aws_lambda_function.this") {
		t.Error("autoinclude config_path = local.x (a stack local) not resolved")
	}
	if !reach(graph.ID{Unit: ".", Module: "stack", Ref: "local.prefix"}, ".terragrunt-stack/app-ai:aws_lambda_function.this") {
		t.Error("autoinclude input reading a stack local not wired to the stack local")
	}
}

// A dependency on a stack directory: outputs are keyed by unit name.
func TestDependencyOnStackDirectory(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack7/live", Options{SourceMap: map[string]string{"github.com/acme/catalog": "testdata/stack7/catalog"}})
	if err != nil || len(res.Failed) != 0 {
		t.Fatalf("err %v failed %+v", err, res.Failed)
	}
	for _, id := range g.Blast([]graph.ID{{Unit: ".terragrunt-stack/db", Ref: "aws_dynamodb_table.this"}}) {
		if id.String() == "peer:aws_lambda_function.this" {
			return
		}
	}
	t.Error("dependency.core.outputs.db.arn (core = a stack directory) not resolved to unit db")
}

// After `stack generate` with no_dot_terragrunt_stack, the nested stack's files (its
// terragrunt.stack.hcl included) sit in the live tree; they must not be read a second time.
func TestGeneratedNestedStackFileNotReadTwice(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack8/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Units) != 1 || len(res.Failed) != 0 {
		t.Fatalf("units %v failed %+v", res.Units, res.Failed)
	}
}

// A failing no_dot stack unit whose generated copy is on disk is reported once.
func TestFailedGeneratedUnitReportedOnce(t *testing.T) {
	g := graph.New()
	res, err := LoadWith(g, "testdata/stack9/live", Options{})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || len(res.Units) != 1 {
		t.Fatalf("units %v failed %+v", res.Units, res.Failed)
	}
}

// enabled on a unit block (Terragrunt docs, hcl/blocks/expansion "enabled vs expansion"):
// statically false drops the unit from generation, true keeps it, and a value we cannot
// evaluate leaves the unit unreadable (reported), never silently dropped.
func TestStackEnabled(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/stack10/live")
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]bool{}
	for _, u := range res.Units {
		units[u] = true
	}
	failed := map[string]bool{}
	for _, f := range res.Failed {
		failed[f.Unit] = true
	}
	if !units[".terragrunt-stack/on"] || failed[".terragrunt-stack/on"] {
		t.Errorf("enabled = true unit not read: units %v failed %v", res.Units, res.Failed)
	}
	if units[".terragrunt-stack/off"] || failed[".terragrunt-stack/off"] {
		t.Errorf("enabled = false unit still present: units %v failed %v", res.Units, res.Failed)
	}
	if !failed[".terragrunt-stack/maybe"] {
		t.Errorf("unevaluable enabled not reported: failed %v", res.Failed)
	}
}

// include in a stack file (Terragrunt docs, hcl/blocks/include "Includes in stack files"): the
// included file adds its unit and stack blocks, evaluated with the including stack's locals.
// A relative source in an included file resolves against the INCLUDING stack's directory
// (checked on Terragrunt 1.2.3): dev2's points at nothing and is reported; dev3's exists from
// there and is read.
func TestStackInclude(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/stack11/live")
	if err != nil {
		t.Fatal(err)
	}
	const a = "dev/.terragrunt-stack/a"
	found := false
	for _, u := range res.Units {
		found = found || u == a
	}
	if !found {
		t.Fatalf("included unit not read: units %v failed %v", res.Units, res.Failed)
	}
	m := map[string]bool{}
	for _, id := range g.Blast([]graph.ID{{Unit: "dev", Module: "stack", Ref: "local.env"}}) {
		m[id.String()] = true
	}
	if !m[a+":terraform_data.r"] {
		t.Errorf("including stack's local does not reach the included unit: %v", m)
	}
	rel := false
	for _, f := range res.Failed {
		rel = rel || f.Unit == "dev2/.terragrunt-stack/r" || f.Unit == "dev2"
	}
	if !rel {
		t.Errorf("relative source in an included stack file not reported: %v", res.Failed)
	}
	ok := false
	for _, u := range res.Units {
		ok = ok || u == "dev3/.terragrunt-stack/r2"
	}
	if !ok {
		t.Errorf("included relative source resolving from the including stack not read: units %v failed %v", res.Units, res.Failed)
	}
}

// expansion on unit and stack blocks (Terragrunt docs, hcl/blocks/expansion), checked by
// applying stack12 with Terragrunt 1.2.3: consumer receives app["web"]'s output through
// unit.app["web"].path, agg receives env["a"]'s u["x"] through dependency.env.outputs.u["x"],
// and shard[1] is dropped by its per-instance enabled.
func TestUnitStackExpansion(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/stack12/live")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %v", res.Failed)
	}
	units := map[string]bool{}
	for _, u := range res.Units {
		units[u] = true
	}
	const ts = ".terragrunt-stack/"
	for _, u := range []string{"app/web", "app/api", "shard/0", "consumer", "agg",
		"env/a/" + ts + "u/x", "env/a/" + ts + "u/y", "env/b/" + ts + "u/x", "env/b/" + ts + "u/y"} {
		if !units[ts+u] {
			t.Errorf("instance %s not read: units %v", u, res.Units)
		}
	}
	if units[ts+"shard/1"] {
		t.Error("shard[1] has enabled = false for its instance and is still read")
	}
	reach := func(id graph.ID) map[string]bool {
		m := map[string]bool{}
		for _, r := range g.Blast([]graph.ID{id}) {
			m[r.Unit] = true
		}
		return m
	}
	out := func(u string) graph.ID { return graph.ID{Unit: ts + u, Ref: "output.id"} }
	if !reach(out("app/web"))[ts+"consumer"] {
		t.Error(`app["web"] does not reach consumer`)
	}
	if reach(out("app/api"))[ts+"consumer"] {
		t.Error(`app["api"] reaches consumer, which reads only app["web"]`)
	}
	if !reach(out("env/a/" + ts + "u/x"))[ts+"agg"] {
		t.Error(`env["a"] u["x"] does not reach agg`)
	}
	for _, u := range []string{"env/a/" + ts + "u/y", "env/b/" + ts + "u/x"} {
		if reach(out(u))[ts+"agg"] {
			t.Errorf("%s reaches agg, which reads only env[\"a\"] u[\"x\"]", u)
		}
	}
	// The stack local feeds both instances' values.
	tier := reach(graph.ID{Unit: ".", Module: "stack", Ref: "local.tier"})
	if !tier[ts+"app/web"] || !tier[ts+"app/api"] {
		t.Errorf("local.tier does not reach both app instances: %v", tier)
	}
	if p := g.Preview(ts+"app/api", []graph.ID{out("app/api")}); len(p.Affected) != 0 || len(p.Kept) != 0 {
		t.Errorf(`preview from app["api"] = %+v, want nothing`, p)
	}
}

// A relative source resolves against the generated directory, not the catalog it was copied
// from (Terragrunt docs, hcl/blocks/stack; terraform.source checked on 1.2.3: x/app plans
// terraform_data.generated from live/mod).
func TestRelativeSourceFromGeneratedDir(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/stack13/live")
	if err != nil {
		t.Fatal(err)
	}
	app := ".terragrunt-stack/x/app"
	if !g.Has(graph.ID{Unit: app, Ref: "terraform_data.generated"}) || g.Has(graph.ID{Unit: app, Ref: "terraform_data.catalog"}) {
		t.Errorf("x/app did not read the module its generated directory points at: units %v failed %v", res.Units, res.Failed)
	}
	env := false
	for _, f := range res.Failed {
		env = env || strings.HasPrefix(f.Unit, ".terragrunt-stack/env")
	}
	if !env {
		t.Errorf("nested stack source that resolves only from the catalog was read: units %v failed %v", res.Units, res.Failed)
	}
}

// Terragrunt checks generated paths after expansion: a path without each.key is a duplicate.
func TestExpansionDuplicatePath(t *testing.T) {
	res, err := Load(graph.New(), "testdata/dupexp/live")
	if err != nil {
		t.Fatal(err)
	}
	dup := false
	for _, f := range res.Failed {
		dup = dup || strings.Contains(f.Err.Error(), "generate the same path")
	}
	for _, u := range res.Units {
		dup = dup && !strings.HasPrefix(u, ".terragrunt-stack/")
	}
	if !dup {
		t.Errorf("duplicate expanded path not reported: units %v failed %v", res.Units, res.Failed)
	}
}

// Stack-level autoinclude (Terragrunt docs, hcl/blocks/autoinclude), checked by applying
// stack14 with Terragrunt 1.2.3: unit "extra" is added to the nested stack, unit "u" replaces
// the nested one (generated at u2, u is gone), "keep" is untouched, and the added blocks'
// values resolve in the declaring stack (local.tier). A dependency in it is rejected.
func TestStackLevelAutoinclude(t *testing.T) {
	g := graph.New()
	res, err := Load(g, "testdata/stack14/live")
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("failed: %v", res.Failed)
	}
	const n = ".terragrunt-stack/env/.terragrunt-stack/"
	units := map[string]bool{}
	for _, u := range res.Units {
		units[u] = true
	}
	for _, u := range []string{"extra-t9", "u2", "keep", "sub/.terragrunt-stack/l"} {
		if !units[n+u] {
			t.Errorf("%s not read: units %v", u, res.Units)
		}
	}
	if units[n+"u"] {
		t.Error("nested unit u was not replaced by the autoinclude's u")
	}
	reach := func(id graph.ID) map[string]bool {
		m := map[string]bool{}
		for _, r := range g.Blast([]graph.ID{id}) {
			m[r.Unit] = true
		}
		return m
	}
	tier := reach(graph.ID{Unit: ".", Module: "stack", Ref: "local.tier"})
	if !tier[n+"extra-t9"] || !tier[n+"u2"] || !tier[n+"sub/.terragrunt-stack/l"] || tier[n+"keep"] {
		t.Errorf("parent local.tier should reach extra-t9, u2 and sub/l, not keep: %v", tier)
	}
	name := reach(graph.ID{Unit: ".terragrunt-stack/env", Module: "stack", Ref: "values.name"})
	if !name[n+"keep"] || name[n+"u2"] {
		t.Errorf("nested values.name should reach keep, not the replacement u2: %v", name)
	}
	bad, err := Load(graph.New(), "testdata/stack14/live-bad")
	if err != nil {
		t.Fatal(err)
	}
	if len(bad.Failed) == 0 {
		t.Errorf("dependency in a stack-level autoinclude not reported: units %v", bad.Units)
	}
}
