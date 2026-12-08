package tgread

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// testdata/filereads: values Terragrunt and Terraform read from files (file(), templatefile(),
// nested read_terragrunt_config, a generated .tfvars, a literal -var). Editing only the file
// must seed the node that reads it; blast missed all of these before 2026-12-02. Each unit
// renders on Terragrunt 1.2.3.
//
// The two sides load from different directories, as blast does (the old revision is read
// from a temporary directory), so a hash that depends on absolute paths shows up here.
func fileReadSeeds(t *testing.T, change func(root string)) (map[string]bool, *graph.Graph) {
	t.Helper()
	a, b := copyTree(t, "testdata/filereads"), copyTree(t, "testdata/filereads")
	change(b)
	before, after := graph.New(), graph.New()
	if _, err := Load(before, filepath.Join(a, "live")); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(after, filepath.Join(b, "live")); err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, id := range graph.Changed(before, after).Seeds {
		got[id.String()] = true
	}
	return got, after
}

func TestFileReadsNoChangeNoSeeds(t *testing.T) {
	got, _ := fileReadSeeds(t, func(string) {})
	if len(got) > 0 {
		t.Errorf("unchanged tree (read from another directory) seeded %v", got)
	}
}

func TestFileReadsSeedTheReader(t *testing.T) {
	cases := []struct {
		name, file, old, new string
		want, notWant        []string
		reach                string // a node the blast of the seeds must reach
	}{
		{"terragrunt local file()", "live/cfg/a.yaml", "one", "two",
			[]string{"a:terragrunt.local.cfg"}, nil, "a:terraform_data.r"},
		{"nested read_terragrunt_config", "live/cfg/inner.hcl", `"one"`, `"two"`,
			[]string{"b:terragrunt.local.outer"}, nil, "b:terraform_data.r"},
		{"generated .tfvars from file()", "live/cfg/c.tfvars", "one", "two",
			[]string{"c:terragrunt.other-channels"}, nil, "c:terraform_data.r"},
		{"literal -var", "live/d/terragrunt.hcl", "in=one", "in=two",
			[]string{"d:terragrunt.other-channels"}, nil, "d:terraform_data.r"},
		{"terraform file() literal path", "mods/reads/files/lit.json", "1", "2",
			[]string{"e:terraform_data.lit"}, []string{"e:terraform_data.pre", "e:terraform_data.tmpl"}, ""},
		{"terraform templatefile()", "mods/reads/files/t.tftpl", "n=", "v2 n=",
			[]string{"e:terraform_data.tmpl"}, []string{"e:terraform_data.lit"}, ""},
		{"terraform path known up to a directory", "mods/reads/policies/app.json", "1", "2",
			[]string{"e:terraform_data.pre"}, []string{"e:terraform_data.lit"}, ""},
		{"terraform path unknown inside a directory name", "mods/reads/env-app/policy.json", "1", "2",
			[]string{"e:terraform_data.mid"}, []string{"e:terraform_data.lit"}, ""},
		{"terraform path unknown: any file in the live tree", "live/cfg/README.txt", "notes", "more notes",
			[]string{"e:terraform_data.unk"}, []string{"e:terraform_data.lit", "a:terragrunt.local.cfg"}, ""},
		{"provider reads a source directory (archive_file -> lambda)", "mods/reads/lambda/index.py", "return 1", "return 2",
			[]string{"e:data.archive_file.zip"}, []string{"e:aws_s3_object.obj"}, "e:aws_lambda_function.fn"},
		{"provider reads a source file (s3 object)", "mods/reads/files/obj.txt", "body", "body v2",
			[]string{"e:aws_s3_object.obj"}, []string{"e:data.archive_file.zip", "e:aws_lambda_function.fn"}, ""},
		{"a file the provider writes is not read", "mods/reads/build/fn.zip", "v1", "v2",
			nil, []string{"e:data.archive_file.zip", "e:aws_lambda_function.fn", "e:aws_s3_object.obj"}, ""},
		{"provider path from a variable: any file in the live tree", "live/cfg/README.txt", "notes", "other notes",
			[]string{"e:aws_lambda_function.byvar"}, []string{"e:aws_lambda_function.fn"}, ""},
		{"path from locals (a chain) is that file", "mods/reads/files/loc.txt", "v1", "v2",
			[]string{"e:terraform_data.byloc"}, []string{"e:terraform_data.lit"}, ""},
		{"path from a child module's argument", "mods/reads/files/child.txt", "v1", "v2",
			[]string{"e:module.child.terraform_data.c", "e:module.child.terraform_data.ct"}, []string{"e:terraform_data.byloc", "e:module.child.terraform_data.d"}, ""},
		{"path from a child module variable's default", "mods/reads/child/dflt.txt", "v1", "v2",
			[]string{"e:module.child.terraform_data.d"}, []string{"e:module.child.terraform_data.c"}, ""},
		{"provider path from a module output is not skipped", "mods/reads/child/out.zip", "v1", "v2",
			[]string{"e:aws_lambda_function.bymod"}, []string{"e:module.child.terraform_data.d"}, ""},
		{"data local_file reads its filename", "mods/reads/files/lf.txt", "v1", "v2",
			[]string{"e:data.local_file.lf"}, []string{"e:terraform_data.byloc"}, ""},
		{"resolved and written paths are not the tree", "live/cfg/README.txt", "notes", "notes again",
			nil, []string{"e:terraform_data.byloc", "e:module.child.terraform_data.c", "e:module.child.terraform_data.d", "e:module.child.terraform_data.ct",
				"e:aws_lambda_function.fn2", "e:data.local_file.lf"}, ""},
		{"conditional path: either branch's file", "mods/reads/files/dev.json", "1", "2",
			[]string{"e:terraform_data.bycond", "e:terraform_data.bylcond", "e:module.child.terraform_data.ccond"}, []string{"e:terraform_data.byloc"}, ""},
		{"conditional path is not the tree", "live/cfg/README.txt", "notes", "notes, conditional",
			nil, []string{"e:terraform_data.bycond", "e:terraform_data.bylcond", "e:module.child.terraform_data.ccond"}, ""},
		{"unknown path ignores configuration files", "mods/reads/main.tf", `input = "x"`, `input = "y"`,
			[]string{"e:terraform_data.none"}, []string{"e:terraform_data.unk"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, g := fileReadSeeds(t, func(root string) { edit(t, filepath.Join(root, c.file), c.old, c.new) })
			for _, w := range c.want {
				if !got[w] {
					t.Errorf("editing %s did not seed %s; seeds %v", c.file, w, got)
				}
			}
			for _, n := range c.notWant {
				if got[n] {
					t.Errorf("editing %s seeded %s, which does not read it", c.file, n)
				}
			}
			if c.reach != "" {
				var seeds []graph.ID
				for _, n := range g.Nodes(nil) {
					if got[n.ID.String()] {
						seeds = append(seeds, n.ID)
					}
				}
				found := false
				for _, id := range g.Blast(seeds) {
					found = found || id.String() == c.reach
				}
				if !found {
					t.Errorf("blast of %v does not reach %s", got, c.reach)
				}
			}
		})
	}
}

func TestCommentInReadConfigIsNoChange(t *testing.T) {
	got, _ := fileReadSeeds(t, func(root string) {
		p := filepath.Join(root, "live/cfg/inner.hcl")
		b, _ := os.ReadFile(p)
		if err := os.WriteFile(p, []byte("# a comment\n"+strings.ReplaceAll(string(b), "=", " = ")), 0o644); err != nil {
			t.Fatal(err)
		}
	})
	if len(got) > 0 {
		t.Errorf("comment and spacing edit in a read_terragrunt_config file seeded %v", got)
	}
}
