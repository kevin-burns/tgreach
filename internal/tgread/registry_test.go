package tgread

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

func TestRegistryKeyIsOneForEverySpelling(t *testing.T) {
	const want = "azure/avm-res-network-virtualnetwork/azurerm"
	for _, s := range []string{
		"tfr:///Azure/avm-res-network-virtualnetwork/azurerm?version=0.23.0",
		"tfr://registry.terraform.io/Azure/avm-res-network-virtualnetwork/azurerm//modules/subnet?version=0.23.0",
		"tfr://registry.opentofu.org/Azure/avm-res-network-virtualnetwork/azurerm",
	} {
		a, ok, err := parseRegistry(s)
		if !ok || err != nil || a.key() != want {
			t.Errorf("parseRegistry(%q) key = %q, %v, %v; want %q", s, a.key(), ok, err, want)
		}
	}
	// --source-map keys: the source spellings, a public host, and v0.2.0's leading "/".
	for _, k := range []string{
		"tfr:///Azure/avm-res-network-virtualnetwork/azurerm",
		"registry.terraform.io/Azure/avm-res-network-virtualnetwork/azurerm",
		"registry.opentofu.org/azure/avm-res-network-virtualnetwork/azurerm",
		"/Azure/avm-res-network-virtualnetwork/azurerm",
		"Azure/avm-res-network-virtualnetwork/azurerm",
	} {
		got, ok := registryKey(k)
		if k == "Azure/avm-res-network-virtualnetwork/azurerm" {
			// Without a host or scheme it is not told apart from a repository path: normRepo
			// keeps its case, so registryKey must leave it alone.
			if ok {
				t.Errorf("registryKey(%q) claimed a bare path", k)
			}
			continue
		}
		if !ok || got != want {
			t.Errorf("registryKey(%q) = %q, %v; want %q", k, got, ok, want)
		}
	}
	// A private registry keeps its host.
	a, _, _ := parseRegistry("tfr://tf.acme.example/Acme/net/aws?version=1.0.0")
	if a.key() != "tf.acme.example/acme/net/aws" {
		t.Errorf("private registry key = %q", a.key())
	}
	if k, ok := registryKey("github.com/acme/catalog"); ok {
		t.Errorf("a git repository was taken for a registry module: %q", k)
	}
	if _, ok, err := parseRegistry("tfr:///Azure/only-two"); !ok || err == nil {
		t.Error("a registry source without NAMESPACE/NAME/PROVIDER was accepted")
	}
}

// cacheTree writes a unit whose terraform.source is src, and a Terragrunt download of
// terraform-azurerm-net under it. The download holds the module's tracked main.tf, a
// generated backend.tf and the copied terragrunt.hcl.
func cacheTree(t *testing.T, src string) (live, download string) {
	t.Helper()
	live = t.TempDir()
	unit := filepath.Join(live, "net")
	download = filepath.Join(unit, ".terragrunt-cache", "h1", "h2")
	for _, d := range []string{filepath.Join(download, ".git"), filepath.Join(download, "modules", "subnet")} {
		if err := os.MkdirAll(d, 0o750); err != nil {
			t.Fatal(err)
		}
	}
	files := map[string]string{
		filepath.Join(unit, "terragrunt.hcl"):                   "terraform {\n  source = \"" + src + "\"\n}\n",
		filepath.Join(download, "terragrunt.hcl"):               "terraform {\n  source = \"" + src + "\"\n}\n",
		filepath.Join(download, "main.tf"):                      "resource \"null_resource\" \"net\" {}\n",
		filepath.Join(download, "backend.tf"):                   "resource \"null_resource\" \"generated\" {}\n",
		filepath.Join(download, "modules", "subnet", "main.tf"): "resource \"null_resource\" \"subnet\" {}\n",
	}
	for p, c := range files {
		if err := os.WriteFile(p, []byte(c), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return live, download
}

func fakeCheckout(remote string, tags ...string) func(string) (Checkout, error) {
	return func(string) (Checkout, error) {
		return Checkout{Remote: remote, Commit: "c1", Tags: tags, Files: []string{"main.tf", "modules/subnet/main.tf"}}, nil
	}
}

func resources(g *graph.Graph) string {
	var out []string
	for _, n := range g.Nodes(nil) {
		if n.Kind == graph.Resource {
			out = append(out, n.ID.String())
		}
	}
	return strings.Join(out, ",")
}

func TestRegistrySourceReadsTheDownloadAtItsVersion(t *testing.T) {
	cases := []struct {
		src, want string
	}{
		{"tfr:///Azure/net/azurerm?version=1.2.0", "net:null_resource.net"},
		{"tfr://registry.terraform.io/Azure/net/azurerm//modules/subnet?version=1.2.0", "net:null_resource.subnet"},
	}
	for _, c := range cases {
		live, _ := cacheTree(t, c.src)
		g := graph.New()
		res, err := LoadWith(g, live, Options{Checkout: fakeCheckout("https://github.com/Azure/terraform-azurerm-net", "v1.2.0")})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Failed) != 0 {
			t.Fatalf("%s: unreadable: %v", c.src, res.Failed[0].Err)
		}
		// backend.tf is Terragrunt's, not the module's: not read from the download.
		if got := resources(g); got != c.want {
			t.Errorf("%s: resources %q, want %q", c.src, got, c.want)
		}
		if n := res.Sources["net"].Note; n != "" {
			t.Errorf("%s: a checked version has a note: %q", c.src, n)
		}
	}
}

func TestRegistrySourceIsUnreadableWhenNoDownloadMatches(t *testing.T) {
	cases := []struct {
		name, src string
		check     func(string) (Checkout, error)
		why       string
	}{
		{"other version", "tfr:///Azure/net/azurerm?version=1.3.0", fakeCheckout("https://github.com/Azure/terraform-azurerm-net", "v1.2.0"), "no download of version 1.3.0"},
		{"other module", "tfr:///Azure/net/azurerm?version=1.2.0", fakeCheckout("https://github.com/Azure/terraform-azurerm-vnet", "v1.2.0"), "no download of version 1.2.0"},
		{"no version", "tfr:///Azure/net/azurerm", fakeCheckout("https://github.com/Azure/terraform-azurerm-net", "v1.2.0"), "no ?version="},
		{"git fails", "tfr:///Azure/net/azurerm?version=1.2.0", func(string) (Checkout, error) { return Checkout{}, errors.New("boom") }, "no download"},
		{"no adapter", "tfr:///Azure/net/azurerm?version=1.2.0", nil, "not read from .terragrunt-cache"},
	}
	for _, c := range cases {
		live, _ := cacheTree(t, c.src)
		res, err := LoadWith(graph.New(), live, Options{Checkout: c.check})
		if err != nil {
			t.Fatal(err)
		}
		if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].Err.Error(), c.why) || !strings.Contains(res.Failed[0].Err.Error(), "--source-map") {
			t.Errorf("%s: want one unreadable unit saying %q and naming --source-map, got %v", c.name, c.why, res.Failed)
		}
	}
}

func TestRegistrySourceRefusesTwoDownloadsAtDifferentCommits(t *testing.T) {
	live, download := cacheTree(t, "tfr:///Azure/net/azurerm?version=1.2.0")
	second := filepath.Join(filepath.Dir(filepath.Dir(download)), "h3", "h4")
	if err := os.MkdirAll(filepath.Join(second, ".git"), 0o750); err != nil {
		t.Fatal(err)
	}
	check := func(dir string) (Checkout, error) {
		co, _ := fakeCheckout("https://github.com/Azure/terraform-azurerm-net", "1.2.0")(dir)
		co.Commit = dir // a different commit for each download
		return co, nil
	}
	res, err := LoadWith(graph.New(), live, Options{Checkout: check})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 1 || !strings.Contains(res.Failed[0].Err.Error(), "different commits") {
		t.Errorf("want one unreadable unit (two commits), got %v", res.Failed)
	}
}

func TestRegistrySourceMapSaysTheVersionWasNotChecked(t *testing.T) {
	live, download := cacheTree(t, "tfr:///Azure/net/azurerm?version=1.2.0")
	clone := t.TempDir()
	if err := os.WriteFile(filepath.Join(clone, "main.tf"), []byte("resource \"null_resource\" \"clone\" {}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = download
	g := graph.New()
	res, err := LoadWith(g, live, Options{SourceMap: map[string]string{"registry.terraform.io/Azure/net/azurerm": clone}, Checkout: fakeCheckout("https://github.com/Azure/terraform-azurerm-net", "v1.2.0")})
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Failed) != 0 {
		t.Fatalf("unreadable: %v", res.Failed[0].Err)
	}
	// --source-map wins over the download, and its version is not known.
	if got := resources(g); got != "net:null_resource.clone" {
		t.Errorf("resources %q, want the clone's", got)
	}
	if n := res.Sources["net"].Note; !strings.Contains(n, "version 1.2.0 not checked") {
		t.Errorf("note = %q", n)
	}
}
