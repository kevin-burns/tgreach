package graphjson

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
	"github.com/kevin-burns/tgreach/internal/tgread"
)

var update = flag.Bool("update", false, "rewrite the golden files")

type tree struct {
	golden    string
	dir       string
	root      bool // a plain Terraform/OpenTofu root module, not a Terragrunt tree
	unitsOnly bool
}

var trees = []tree{
	{golden: "lab-aws", dir: "../tgread/testdata/lab-aws/live"},               // Terragrunt: dependency outputs, a local module
	{golden: "floor", dir: "../tgread/testdata/floor"},                        // unreadable units, remote sources, ordering-only
	{golden: "floor-units", dir: "../tgread/testdata/floor", unitsOnly: true}, // the same at unit level
	{golden: "tg2", dir: "../tgread/testdata/tg2"},                            // unresolved references, generated files
	{golden: "root", dir: "../hclread/testdata/root", root: true},             // one root module: local, missing and remote calls
}

func export(t *testing.T, tr tree) []byte {
	t.Helper()
	g := graph.New()
	var res tgread.Result
	var err error
	if tr.root {
		res, err = tgread.LoadRoot(g, tr.dir)
	} else {
		res, err = tgread.LoadWith(g, tr.dir, tgread.Options{})
	}
	if err != nil {
		t.Fatal(err)
	}
	input := "live"
	if tr.root {
		input = "root"
	}
	var buf bytes.Buffer
	if err := Write(&buf, Build(g, res, Options{Base: tr.dir, Input: input, UnitsOnly: tr.unitsOnly, Version: "test"})); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// TestGolden pins the document for real trees. Run `go test ./internal/graphjson -update`
// after a deliberate change, and read the diff: it is the contract changing.
func TestGolden(t *testing.T) {
	for _, tr := range trees {
		t.Run(tr.golden, func(t *testing.T) {
			got := export(t, tr)
			path := filepath.Join("testdata", tr.golden+".json")
			if *update {
				if err := os.WriteFile(path, got, 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("export differs from %s (rerun with -update if intended)\n%s", path, firstDiff(want, got))
			}
		})
	}
}

// TestDeterministic: every load walks Go maps in a new order; the bytes must not change.
func TestDeterministic(t *testing.T) {
	for _, tr := range trees {
		t.Run(tr.golden, func(t *testing.T) {
			first := export(t, tr)
			for i := 0; i < 20; i++ {
				if again := export(t, tr); !bytes.Equal(first, again) {
					t.Fatalf("run %d differs\n%s", i, firstDiff(first, again))
				}
			}
		})
	}
}

// TestNoMachinePaths: the document must not depend on where the tree is checked out.
func TestNoMachinePaths(t *testing.T) {
	wd, _ := os.Getwd()
	repo := filepath.Dir(filepath.Dir(wd))
	for _, tr := range trees {
		if b := export(t, tr); bytes.Contains(b, []byte(repo)) {
			i := bytes.Index(b, []byte(repo))
			t.Errorf("%s: absolute path in export: ...%s...", tr.golden, b[max(0, i-80):min(len(b), i+80)])
		}
	}
}

// TestContract checks the fields a consumer relies on, independently of the golden bytes.
func TestContract(t *testing.T) {
	var doc Document
	if err := json.Unmarshal(export(t, trees[0]), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.SchemaVersion != 1 || doc.Level != "node" || doc.Nodes == nil || doc.Edges == nil {
		t.Fatalf("header: %+v", doc)
	}
	ids := map[string]Node{}
	for _, n := range *doc.Nodes {
		ids[n.ID] = n
		if (n.Kind == "resource" || n.Kind == "data") && (n.Type == "" || n.ProviderPrefix == "") {
			t.Errorf("%s: resource without type or provider prefix", n.ID)
		}
	}
	for _, e := range *doc.Edges {
		if _, ok := ids[e.Dependency]; !ok {
			t.Errorf("edge from unknown node %s", e.Dependency)
		}
		if _, ok := ids[e.Dependent]; !ok {
			t.Errorf("edge to unknown node %s", e.Dependent)
		}
		if len(e.Reasons) == 0 {
			t.Errorf("edge %s -> %s without a reason", e.Dependency, e.Dependent)
		}
	}
	units := map[string]bool{}
	for _, u := range doc.Units {
		units[u.Name] = true
	}
	for _, d := range doc.UnitDependencies {
		if !units[d.Dependent] || !units[d.Dependency] {
			t.Errorf("unit dependency on an unknown unit: %+v", d)
		}
	}

	// A data source carries its type without the data. prefix.
	if n := ids["app:data.aws_ami.base"]; n.ID != "" && (n.Type != "aws_ami" || n.ProviderPrefix != "aws") {
		t.Errorf("data source: %+v", n)
	}

	// Units only: no node-level keys at all, so absent is distinguishable from empty.
	b := export(t, tree{dir: trees[0].dir, unitsOnly: true})
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"nodes", "edges", "unresolved"} {
		if _, ok := raw[k]; ok {
			t.Errorf("units-only export has %q", k)
		}
	}
	if string(raw["level"]) != `"unit"` {
		t.Errorf("level = %s", raw["level"])
	}
}

// TestHonesty: what could not be read is in the document, and never as a resource.
func TestHonesty(t *testing.T) {
	var doc Document
	if err := json.Unmarshal(export(t, trees[1]), &doc); err != nil {
		t.Fatal(err)
	}
	unreadable := map[string]UnreadableUnit{}
	for _, u := range doc.UnreadableUnits {
		unreadable[u.Unit] = u
	}
	if u, ok := unreadable["live/remote-near"]; !ok || !u.DependenciesKnown || !strings.Contains(u.Error, "--source-map") {
		t.Errorf("remote-near: %+v", u)
	}
	if u := unreadable["live/broken"]; u.DependenciesKnown {
		t.Errorf("broken: dependencies cannot be known: %+v", u)
	}
	for _, u := range doc.Units {
		if u.Name == "live/remote-near" && (u.Readable || u.Source == "" || u.SourceDir != "") {
			t.Errorf("an unmapped remote unit keeps its source string and has no directory: %+v", u)
		}
	}
	for _, n := range *doc.Nodes {
		if n.Ref == tgread.Unreadable && (n.Kind != "placeholder" || n.Placeholder != "unreadable_unit" || n.Type != "") {
			t.Errorf("placeholder drawn as a resource: %+v", n)
		}
	}
	var ordering bool
	for _, d := range doc.UnitDependencies {
		ordering = ordering || d.OrderingOnly
	}
	if !ordering {
		t.Error("floor has ordering-only dependencies; none exported")
	}

	var tg2 Document
	if err := json.Unmarshal(export(t, trees[3]), &tg2); err != nil {
		t.Fatal(err)
	}
	if len(*tg2.Unresolved) == 0 {
		t.Error("tg2 has unresolved references; none exported")
	}
}

// TestModuleCalls: a module call carries its source as written, and the directory read for
// it only when one was read.
func TestModuleCalls(t *testing.T) {
	var doc Document
	if err := json.Unmarshal(export(t, trees[4]), &doc); err != nil {
		t.Fatal(err)
	}
	want := map[string][2]string{
		"root:module.kids":   {"../child", "../child"},
		"root:module.remote": {"terraform-aws-modules/vpc/aws", ""},
		"root:module.ghost":  {"../does-not-exist", ""},
	}
	for _, n := range *doc.Nodes {
		if w, ok := want[n.ID]; ok {
			if n.Kind != "module" || n.Source != w[0] || n.SourceDir != w[1] {
				t.Errorf("%s: source %q dir %q, want %q %q", n.ID, n.Source, n.SourceDir, w[0], w[1])
			}
			delete(want, n.ID)
		}
	}
	for id := range want {
		t.Errorf("%s not exported", id)
	}
}

func firstDiff(a, b []byte) string {
	al, bl := strings.Split(string(a), "\n"), strings.Split(string(b), "\n")
	for i := 0; i < len(al) || i < len(bl); i++ {
		var x, y string
		if i < len(al) {
			x = al[i]
		}
		if i < len(bl) {
			y = bl[i]
		}
		if x != y {
			return "line " + strconv.Itoa(i+1) + ":\n  want: " + x + "\n  got:  " + y
		}
	}
	return ""
}
