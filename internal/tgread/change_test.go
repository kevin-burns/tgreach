package tgread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// copyTree copies testdata/tg2 into a temp dir so a test can edit one file.
func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		if d.IsDir() {
			return os.MkdirAll(filepath.Join(dst, rel), 0o755)
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(dst, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

func edit(t *testing.T, path, old, new string) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), old) {
		t.Fatalf("%s: %q not found", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func seedsAfter(t *testing.T, change func(root string)) map[string]bool {
	t.Helper()
	root := copyTree(t, "testdata/tg2")
	before := graph.New()
	if _, err := Load(before, filepath.Join(root, "live")); err != nil {
		t.Fatal(err)
	}
	change(root)
	after := graph.New()
	if _, err := Load(after, filepath.Join(root, "live")); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range graph.Changed(before, after).Seeds {
		got[id.String()] = true
	}
	return got
}

func TestNoChangeNoSeeds(t *testing.T) {
	got := seedsAfter(t, func(string) {})
	for s := range got {
		if !strings.Contains(s, Unreadable) {
			t.Errorf("unchanged tree seeded %s", s)
		}
	}
}

func TestInputEditSeedsTheVariable(t *testing.T) {
	got := seedsAfter(t, func(root string) {
		edit(t, filepath.Join(root, "live/env/vpc/terragrunt.hcl"), `cidr = "10.0.0.0/16"`, `cidr = "10.9.0.0/16"`)
	})
	if !got["env/vpc:var.cidr"] {
		t.Errorf("input edit did not seed env/vpc:var.cidr: %v", got)
	}
}

func TestDependencyRetargetSeedsItsConsumers(t *testing.T) {
	root := copyTree(t, "testdata/tg2")
	live := filepath.Join(root, "live")
	before := graph.New()
	if _, err := Load(before, live); err != nil {
		t.Fatal(err)
	}
	edit(t, filepath.Join(live, "env/after-broken/terragrunt.hcl"), `config_path = "../broken"`, `config_path = "../vpc"`)
	after := graph.New()
	if _, err := Load(after, live); err != nil {
		t.Fatal(err)
	}
	for _, id := range after.Blast(graph.Changed(before, after).Seeds) {
		if id.String() == "env/after-broken:aws_security_group.app" {
			return
		}
	}
	t.Error("retargeted dependency does not reach the resource consuming its output")
}

func TestSourceBumpSeedsTheWholeUnit(t *testing.T) {
	root := copyTree(t, "testdata/tg2")
	live := filepath.Join(root, "live")
	before := graph.New()
	if _, err := Load(before, live); err != nil {
		t.Fatal(err)
	}
	edit(t, filepath.Join(live, "env/gen/terragrunt.hcl"), `source = "../../../modules//vpc"`, `source = "../../../modules//vpc?ref=v2"`)
	after := graph.New()
	if _, err := Load(after, live); err != nil {
		t.Fatal(err)
	}
	var seeds []graph.ID
	for _, id := range graph.Changed(before, after).Seeds {
		if id.Unit == "env/gen" {
			seeds = append(seeds, id)
		}
	}
	reached := map[string]bool{}
	for _, id := range after.Blast(seeds) {
		reached[id.String()] = true
	}
	if !reached["env/gen:aws_vpc.this"] || !reached["env/gen:aws_thing.gen"] {
		t.Errorf("source bump does not reach the whole unit: seeds %v", seeds)
	}
}

// Editing an extra_arguments env_vars value changes the run: the unit's variables are seeded.
func TestOtherChannelEditIsSeeded(t *testing.T) {
	root := copyTree(t, "testdata/chan")
	live := filepath.Join(root, "live")
	before := graph.New()
	if _, err := Load(before, live); err != nil {
		t.Fatal(err)
	}
	edit(t, filepath.Join(live, "b/terragrunt.hcl"), `commands = ["plan"]`, `commands = ["plan", "apply"]`)
	after := graph.New()
	if _, err := Load(after, live); err != nil {
		t.Fatal(err)
	}
	for _, id := range after.Blast(graph.Changed(before, after).Seeds) {
		if id.String() == "b:terraform_data.r" {
			return
		}
	}
	t.Error("edit in extra_arguments not seeded")
}

// Content hashes must not depend on map iteration order: loading the same tree twice gives no
// seeds, also for units with several expressions outside inputs (found with --since X --until X).
func TestHashesAreDeterministic(t *testing.T) {
	for i := 0; i < 5; i++ {
		a, b := graph.New(), graph.New()
		if _, err := Load(a, "testdata/lab-style/live"); err != nil {
			t.Fatal(err)
		}
		if _, err := Load(b, "testdata/lab-style/live"); err != nil {
			t.Fatal(err)
		}
		if s := graph.Changed(a, b).Seeds; len(s) != 0 {
			t.Fatalf("same tree loaded twice seeds %v", s)
		}
	}
}

// A file read with read_terragrunt_config changes no block text in the units that read it; its
// content must still seed them (found replaying a real repository's history: env_vars.hcl edits).
func TestReadConfigFileEditIsSeeded(t *testing.T) {
	got := seedsAfter(t, func(root string) {
		edit(t, filepath.Join(root, "live/env/env.hcl"), `env = "dev"`, `env = "prod"`)
	})
	if !got["env/vpc:terragrunt.local.env_vars"] {
		t.Errorf("edit of a read_terragrunt_config file did not seed the reading local: %v", got)
	}
}

// outputs block (experimental outputs-block; Terragrunt docs, hcl/blocks/outputs): a
// mock_value edit reaches the dependents that read that output, not the unit's own resources
// and not dependents of its other outputs. Before, the block went to the unit's "other
// channels": a mock edit reached the unit's own resources and none of its dependents.
// Checked with Terragrunt 1.2.3 (TG_EXPERIMENT=outputs-block): eks renders vpc_id = "mock-vpc".
func TestOutputsBlockMockEdit(t *testing.T) {
	root := copyTree(t, "testdata/outblock")
	live := filepath.Join(root, "live")
	blastAfter := func(old, new string) map[string]bool {
		before := graph.New()
		if _, err := Load(before, live); err != nil {
			t.Fatal(err)
		}
		edit(t, filepath.Join(live, "vpc/terragrunt.hcl"), old, new)
		after := graph.New()
		if _, err := Load(after, live); err != nil {
			t.Fatal(err)
		}
		m := map[string]bool{}
		for _, id := range after.Blast(graph.Changed(before, after).Seeds) {
			m[id.String()] = true
		}
		edit(t, filepath.Join(live, "vpc/terragrunt.hcl"), new, old)
		return m
	}
	ownResource := func(m map[string]bool) bool { // a mock never changes the unit's own resources
		for k := range m {
			if strings.HasPrefix(k, "vpc:terraform_data.") {
				return true
			}
		}
		return false
	}
	b := blastAfter(`mock_value = ["${local.mock_prefix}-subnet"]`, `mock_value = ["subnet-literal"]`)
	if !b["eks:terraform_data.uses_subnets"] {
		t.Errorf("subnet_ids mock edit does not reach its consumer: %v", b)
	}
	if b["eks:terraform_data.uses_vpc"] || ownResource(b) {
		t.Errorf("subnet_ids mock edit reaches vpc_id's consumer or vpc itself: %v", b)
	}
	b = blastAfter(`mock_prefix = "mock"`, `mock_prefix = "fake"`)
	if !b["eks:terraform_data.uses_subnets"] || !b["eks:terraform_data.uses_vpc"] || ownResource(b) {
		t.Errorf("local feeding both mocks should reach both consumers and not vpc: %v", b)
	}
	b = blastAfter(`allowed_commands = ["validate", "plan"]`, `allowed_commands = ["plan"]`)
	if !b["eks:terraform_data.uses_subnets"] || !b["eks:terraform_data.uses_vpc"] || ownResource(b) {
		t.Errorf("mock_strategy edit should reach every mock's consumers: %v", b)
	}
}
