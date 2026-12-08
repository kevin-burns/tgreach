package tgread

import (
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// The preview floor: dependents we cannot reason about through data edges are kept, with a
// reason; a dependent that reads the changed output is affected.
func TestPreviewFloorFromConfig(t *testing.T) {
	g := graph.New()
	if _, err := Load(g, "testdata/floor/live"); err != nil {
		t.Fatal(err)
	}
	p := g.Preview("a", []graph.ID{{Unit: "a", Ref: "output.id"}})
	if len(p.Affected) != 1 || p.Affected[0] != "data" {
		t.Errorf("affected = %v, want [data]", p.Affected)
	}
	// skip reads output "name", which this change does not touch; only skip_outputs makes it
	// ordering-only (mocks are used, so the read is no evidence). broken is unreadable with
	// unknown dependencies (its include does not evaluate). remote-near and badmod-near are
	// unreadable (unmapped remote source, module that does not parse) but their dependency
	// blocks were salvaged: they depend on a. after-remote reads a kept unit.
	for _, u := range []string{"paths", "skip", "unused", "after-paths", "broken", "remote-near", "badmod-near", "after-remote"} {
		if p.Kept[u] == "" {
			t.Errorf("%s not kept (dependencies paths / skip_outputs / unread outputs / downstream of kept / unreadable); kept = %v", u, p.Kept)
		}
	}
	// Salvaged unreadable units that depend only on z: nothing they depend on changes. reads
	// reads a's unchanged output "name" through read_terragrunt_config: a data edge, not kept.
	for _, u := range []string{"remote-far", "badmod-far", "z", "reads"} {
		if p.Kept[u] != "" {
			t.Errorf("%s kept: %q", u, p.Kept[u])
		}
	}
}
