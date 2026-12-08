package tgread

import (
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// The spike's AWS lab: network -> app <- iam, wired by dependency blocks.
const lab = "testdata/lab-aws/live"

func blast(t *testing.T, seed graph.ID) map[string]bool {
	t.Helper()
	g := graph.New()
	if _, err := Load(g, lab); err != nil {
		t.Fatal(err)
	}
	if !g.Has(seed) {
		t.Fatalf("seed %s not in graph", seed)
	}
	m := map[string]bool{}
	for _, id := range g.Blast([]graph.ID{seed}) {
		m[id.String()] = true
	}
	return m
}

func TestCrossUnitEdges(t *testing.T) {
	cases := []struct {
		seed      graph.ID
		mustReach string
	}{
		{graph.ID{Unit: "network", Ref: "var.subnets"}, "app:aws_instance.app"},
		{graph.ID{Unit: "iam", Ref: "var.app_name"}, "app:aws_instance.app"},
		{graph.ID{Unit: "network", Ref: "aws_security_group.app"}, "app:aws_instance.app"},
	}
	for _, c := range cases {
		if !blast(t, c.seed)[c.mustReach] {
			t.Errorf("blast(%s) does not reach %s", c.seed, c.mustReach)
		}
	}
}

func TestCrossUnitPrecision(t *testing.T) {
	b := blast(t, graph.ID{Unit: "network", Ref: "var.subnets"})
	for _, notIn := range []string{"iam:aws_iam_role.app", "app:aws_s3_bucket.artifacts", "network:aws_s3_bucket.flow_logs"} {
		if b[notIn] {
			t.Errorf("blast(network:var.subnets) reaches %s, which does not depend on it", notIn)
		}
	}
}

func TestGeneratedProviderIsLoaded(t *testing.T) {
	g := graph.New()
	if _, err := Load(g, lab); err != nil {
		t.Fatal(err)
	}
	if !g.Has(graph.ID{Unit: "app", Ref: "provider.aws"}) {
		t.Fatal("provider.aws from root.hcl generate block not in the app unit")
	}
}

// Every spelling of one remote is one --source-map key (terragrunt-aws writes
// git::git@github.com:owner/repo.git//dir, 2026-12-01).
func TestNormRepo(t *testing.T) {
	for _, in := range []string{
		"github.com/acme/catalog",
		"github.com/acme/catalog/",
		"git::https://github.com/acme/catalog.git",
		"https://github.com/acme/catalog",
		"git@github.com:acme/catalog.git",
		"git::git@github.com:acme/catalog",
		"ssh://git@github.com/acme/catalog.git",
		"https://GitHub.com/Acme/Catalog.git",
	} {
		if got := normRepo(in); got != "github.com/acme/catalog" {
			t.Errorf("normRepo(%q) = %q, want github.com/acme/catalog", in, got)
		}
	}
	if got := normRepo("git::ssh://git@gitlab.example.com:2222/acme/catalog.git"); got != "gitlab.example.com:2222/acme/catalog" {
		t.Errorf("ssh URL with a port: got %q", got)
	}
	if got := normRepo("https://Git.Example.com/Acme/Catalog"); got != "git.example.com/Acme/Catalog" {
		t.Errorf("non-GitHub path case must be kept, host lowered: got %q", got)
	}
}
