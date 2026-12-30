package tgread

import (
	"fmt"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

// Registry module sources: tfr://HOST/NAMESPACE/NAME/PROVIDER[//SUBDIR][?version=V].
//
// tfr:/// (no host) is the default registry: registry.opentofu.org when Terragrunt runs
// OpenTofu, registry.terraform.io when it runs Terraform, registry.opentofu.org when it cannot
// tell, or TG_TF_DEFAULT_REGISTRY_HOST (Terragrunt docs, hcl/blocks/terraform, "Module
// sources"). The two public registries serve the same modules from the same repositories
// (checked 2026-12-30 with Terragrunt 1.2.4: both spellings of an AVM module downloaded the
// same commit), so a public module has one key, NAMESPACE/NAME/PROVIDER, whatever its
// spelling. A private registry keeps its host in the key.

// publicRegistries are the registry hosts that share one key.
var publicRegistries = map[string]bool{"registry.opentofu.org": true, "registry.terraform.io": true}

type registryAddr struct {
	host                      string // "" for tfr:///
	namespace, name, provider string
	sub                       string // the //SUBDIR, without the slashes
	version                   string // ?version=, "" when none
}

// parseRegistry reads a tfr:// source. ok is false when src is not one.
func parseRegistry(src string) (a registryAddr, ok bool, err error) {
	rest, found := strings.CutPrefix(src, "tfr://")
	if !found {
		return a, false, nil
	}
	if i := strings.Index(rest, "?"); i >= 0 {
		q, qerr := url.ParseQuery(rest[i+1:])
		if qerr != nil {
			return a, true, fmt.Errorf("registry source %q: %w", src, qerr)
		}
		a.version = q.Get("version")
		rest = rest[:i]
	}
	a.host, rest, _ = strings.Cut(rest, "/")
	a.host = strings.ToLower(a.host)
	if i := strings.Index(rest, "//"); i >= 0 {
		rest, a.sub = rest[:i], strings.Trim(rest[i+2:], "/")
	}
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	if len(parts) != 3 || parts[0] == "" || parts[1] == "" || parts[2] == "" {
		return a, true, fmt.Errorf("registry source %q: want tfr://HOST/NAMESPACE/NAME/PROVIDER", src)
	}
	a.namespace, a.name, a.provider = parts[0], parts[1], parts[2]
	return a, true, nil
}

// key is the --source-map key of the module. Registry addresses ignore case.
func (a registryAddr) key() string {
	k := strings.ToLower(a.namespace + "/" + a.name + "/" + a.provider)
	if a.host != "" && !publicRegistries[a.host] {
		k = a.host + "/" + k
	}
	return k
}

// registryKey makes a --source-map key given for a registry module match key(): the
// tfr:// spellings, a public registry host followed by the module, or the module with a
// leading "/" (what tgreach v0.2.0 asked for, for tfr:///). ok is false for other keys.
func registryKey(k string) (string, bool) {
	if a, ok, err := parseRegistry(k); ok && err == nil {
		return a.key(), true
	}
	if rest, found := strings.CutPrefix(k, "/"); found && strings.Count(strings.Trim(rest, "/"), "/") == 2 {
		return strings.ToLower(strings.Trim(rest, "/")), true
	}
	host, rest, _ := strings.Cut(k, "/")
	if publicRegistries[strings.ToLower(host)] {
		return strings.ToLower(strings.Trim(rest, "/")), true
	}
	return "", false
}

// Checkout is what a git checkout holds, as the Options.Checkout adapter reports it.
type Checkout struct {
	Remote string   // remote.origin.url
	Commit string   // HEAD
	Tags   []string // tags pointing at HEAD
	Files  []string // files tracked at HEAD, slash-separated, relative to the checkout
}

// resolveRegistry finds the module directory for a registry source: a --source-map clone
// (read as checked out: note says the version was not checked), or the copy Terragrunt
// downloaded into the unit's .terragrunt-cache. only lists the configuration files of that
// copy to read (nil: every file of the directory).
func resolveRegistry(dir, src string, a registryAddr, opts Options) (moduleDir string, only []string, note string, err error) {
	if local, ok := opts.SourceMap[a.key()]; ok {
		if a.version != "" {
			note = fmt.Sprintf("version %s not checked: read from the --source-map directory as it is", a.version)
		}
		return filepath.Join(local, a.sub), nil, note, nil
	}
	fail := func(why string) (string, []string, string, error) {
		return "", nil, "", fmt.Errorf("registry source %q: %s; run terragrunt init in the unit, or map %q to a local clone with --source-map", src, why, a.key())
	}
	if a.version == "" {
		return fail("no ?version=, so a downloaded copy cannot be checked")
	}
	if opts.Checkout == nil {
		return fail("not read from .terragrunt-cache")
	}
	// Terragrunt downloads into <unit>/.terragrunt-cache/<hash>/<hash> (TG_DOWNLOAD_DIR moves
	// it). The hashes are not documented and record neither source nor version, so each copy
	// is checked by what it is: a checkout of the module's repository at the version's tag.
	candidates, _ := filepath.Glob(filepath.Join(dir, ".terragrunt-cache", "*", "*"))
	sort.Strings(candidates)
	var match string
	var co Checkout
	for _, c := range candidates {
		if fi, err := os.Lstat(filepath.Join(c, ".git")); err != nil || !fi.IsDir() {
			continue
		}
		got, err := opts.Checkout(c)
		if err != nil || !a.isRepo(got.Remote) || !hasVersion(got.Tags, a.version) {
			continue
		}
		if match != "" && got.Commit != co.Commit {
			return fail(fmt.Sprintf("two downloads of version %s at different commits", a.version))
		}
		if match == "" {
			match, co = c, got
		}
	}
	if match == "" {
		return fail(fmt.Sprintf("no download of version %s in %s", a.version, filepath.Join(dir, ".terragrunt-cache")))
	}
	// Terragrunt copies the unit's own files and its generated files into the working
	// directory; only files the module's repository tracks are the module.
	prefix := ""
	if a.sub != "" {
		prefix = a.sub + "/"
	}
	only = []string{}
	for _, f := range co.Files {
		if rest, ok := strings.CutPrefix(f, prefix); ok && !strings.Contains(rest, "/") {
			only = append(only, rest)
		}
	}
	return filepath.Join(match, filepath.FromSlash(a.sub)), only, "", nil
}

// isRepo: the public registries require a module's GitHub repository to be named
// terraform-PROVIDER-NAME under the namespace (registry publishing rules). A download from
// any other repository is not this module.
func (a registryAddr) isRepo(remote string) bool {
	r := strings.TrimSuffix(strings.ToLower(remote), ".git")
	if i := strings.Index(r, "://"); i >= 0 {
		r = r[i+3:]
	} else if i := strings.Index(r, "@"); i >= 0 { // git@github.com:owner/repo
		r = strings.Replace(r[i+1:], ":", "/", 1)
	}
	owner, repo := path.Split(r)
	owner = path.Base(strings.TrimSuffix(owner, "/"))
	return owner == strings.ToLower(a.namespace) && repo == strings.ToLower("terraform-"+a.provider+"-"+a.name)
}

// hasVersion: a module version V is published from tag V or vV.
func hasVersion(tags []string, v string) bool {
	for _, t := range tags {
		if t == v || t == "v"+v {
			return true
		}
	}
	return false
}
