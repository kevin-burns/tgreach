package tgread

import (
	"os"
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// testdata/lint: every unit but ok and up fails `terragrunt render` on 1.2.3 (checked
// 2026-12-01, GS_LINT_FIXTURE_UNSET unset); ok and up render.
func TestWarningsMatchTerragruntRejections(t *testing.T) {
	os.Unsetenv("GS_LINT_FIXTURE_UNSET")
	res, err := Load(graph.New(), "testdata/lint/live")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{ // unit -> part of the one warning it must get
		"local-dep":      "local v reads dependency",
		"two-locals":     "a second locals block",
		"gen-noifexists": `generate "x" has no if_exists`,
		"include-dep":    "include.c.dependency.u.outputs.id",
		"getenv":         `get_env("GS_LINT_FIXTURE_UNSET") has no default`,
		"values":         "values.x in a unit no stack generates",
		"missing-dep":    "config_path does-not-exist does not exist",
		"reads-missing":  "config_path ../up does not exist",
	}
	got := map[string][]string{}
	for _, w := range res.Warnings {
		got[w.Unit] = append(got[w.Unit], w.Pos+": "+w.Msg)
	}
	for u, part := range want {
		if len(got[u]) != 1 || !strings.Contains(got[u][0], part) {
			t.Errorf("%s: want one warning containing %q, got %q", u, part, got[u])
		}
	}
	for u, ws := range got {
		if _, ok := want[u]; !ok {
			t.Errorf("%s renders in Terragrunt but got warnings %q", u, ws)
		}
	}
	// The included file's problem is reported where it is written.
	if ws := got["two-locals"]; len(ws) == 1 && !strings.HasPrefix(ws[0], "two-locals.hcl:2:") {
		t.Errorf("two-locals: want position two-locals.hcl:2, got %q", ws[0])
	}
}

func TestGetEnvSetHereIsNoWarning(t *testing.T) {
	t.Setenv("GS_LINT_FIXTURE_UNSET", "x")
	res, err := Load(graph.New(), "testdata/lint/live")
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range res.Warnings {
		if w.Unit == "getenv" {
			t.Errorf("get_env of a set variable reported: %s", w.Msg)
		}
	}
}

// A stack-generated unit has values, and its dependencies on sibling units point into
// .terragrunt-stack, which need not exist before `stack generate`: neither is a warning. Only
// catalog templates read as plain units (catalog/units/*) are reported.
func TestStackUnitsAreNoWarning(t *testing.T) {
	for _, d := range []string{"stack2", "stack6", "stack7", "stack12"} {
		res, err := Load(graph.New(), "testdata/"+d)
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Warnings) == 0 {
			t.Errorf("%s: want the catalog template's values warning, got none", d)
		}
		for _, w := range res.Warnings {
			if !strings.HasPrefix(w.Unit, "catalog/units/") || !strings.Contains(w.Msg, "no stack generates") {
				t.Errorf("%s: unexpected warning on %s: %s: %s", d, w.Unit, w.Pos, w.Msg)
			}
		}
	}
}
