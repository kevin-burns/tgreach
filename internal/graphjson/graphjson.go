// Package graphjson is the `tgreach graph --json` export: the dependency graph tgreach builds,
// as a versioned, documented JSON document (docs/graph-json.md) that other tools can draw or
// query without parsing HCL.
//
// The document is a public contract. Fields may be added without changing SchemaVersion;
// removing or renaming a field, or changing what one means, increments it. Everything is
// sorted, so the same tree gives the same bytes.
//
// What stays out: content hashes (the reader decides what they mean, and it may change
// between releases) and Terragrunt lint warnings (not facts about the graph).
package graphjson

import (
	"encoding/json"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/kevin-burns/tgreach/internal/graph"
	"github.com/kevin-burns/tgreach/internal/hclread"
	"github.com/kevin-burns/tgreach/internal/tgread"
)

// SchemaVersion is the version of the document's shape.
const SchemaVersion = 1

// Document is the export.
type Document struct {
	SchemaVersion  int    `json:"schema_version"`
	TgreachVersion string `json:"tgreach_version"`
	Input          string `json:"input"` // "live" (a Terragrunt tree) or "root" (one root module)
	Level          string `json:"level"` // "node", or "unit" when nodes, edges and unresolved are left out

	Units            []Unit           `json:"units"`
	UnitDependencies []UnitDependency `json:"unit_dependencies"`
	Nodes            *[]Node          `json:"nodes,omitempty"`
	Edges            *[]Edge          `json:"edges,omitempty"`

	// Honesty: where the graph is incomplete or deliberately coarse.
	Widenings       []Widening       `json:"widenings"`
	Unresolved      *[]Unresolved    `json:"unresolved,omitempty"`
	UnreadableUnits []UnreadableUnit `json:"unreadable_units"`
	NotRead         []string         `json:"not_read"`

	Advisory string `json:"advisory"`
}

// Unit is a Terragrunt unit (or "root" for a single root module).
type Unit struct {
	Name      string `json:"name"`
	Readable  bool   `json:"readable"`
	Source    string `json:"source,omitempty"`     // terraform.source as Terragrunt evaluates it
	SourceDir string `json:"source_dir,omitempty"` // the module directory read for it
	// SourceNote: what resolving the source did not check, e.g. a registry module version
	SourceNote string `json:"source_note,omitempty"`
}

// UnitDependency is a dependency between units.
type UnitDependency struct {
	Dependent    string `json:"dependent"`
	Dependency   string `json:"dependency"`
	OrderingOnly bool   `json:"ordering_only"`
}

// Node is a block of configuration.
type Node struct {
	ID     string `json:"id"`
	Unit   string `json:"unit"`
	Module string `json:"module"`
	Ref    string `json:"ref"`
	Kind   string `json:"kind"`
	Layer  string `json:"layer"` // terraform, terragrunt or stack
	Pos    string `json:"pos,omitempty"`

	// Resources and data sources.
	Type           string `json:"type,omitempty"`
	ProviderPrefix string `json:"provider_prefix,omitempty"`

	// Module calls.
	Source    string `json:"source,omitempty"`
	SourceDir string `json:"source_dir,omitempty"`

	// Placeholder nodes stand for configuration that could not be read.
	Placeholder string `json:"placeholder,omitempty"`
}

// Edge points from a dependency to the node that depends on it.
type Edge struct {
	Dependency string   `json:"dependency"`
	Dependent  string   `json:"dependent"`
	Reasons    []string `json:"reasons"`
}

// Widening is a place where precision was given up so the blast stays sound.
type Widening struct {
	At           string `json:"at"`
	Why          string `json:"why"`
	ReachesNodes int    `json:"reaches_nodes"`
}

// Unresolved lists the references of one node that matched nothing.
type Unresolved struct {
	Node       string   `json:"node"`
	References []string `json:"references"`
}

// UnreadableUnit is a unit whose configuration could not be read.
type UnreadableUnit struct {
	Unit              string `json:"unit"`
	Error             string `json:"error"`
	DependenciesKnown bool   `json:"dependencies_known"`
}

// Options say what to export.
type Options struct {
	Base      string // the tree's directory: paths under it are written relative to it
	Input     string // "live" or "root"
	UnitsOnly bool
	Version   string // tgreach's version
}

// Advisory is the same caveat the other commands print.
const Advisory = "advisory: value-coupled references, external code and drift are not modelled"

// Build exports g and what the load that built it returned.
func Build(g *graph.Graph, res tgread.Result, opts Options) Document {
	p := paths{base: opts.Base}
	if abs, err := filepath.Abs(opts.Base); err == nil {
		p.base = abs
	}
	doc := Document{
		SchemaVersion:    SchemaVersion,
		TgreachVersion:   opts.Version,
		Input:            opts.Input,
		Level:            "node",
		Units:            []Unit{},
		UnitDependencies: []UnitDependency{},
		Widenings:        []Widening{},
		UnreadableUnits:  []UnreadableUnit{},
		NotRead:          []string{},
		Advisory:         Advisory,
	}

	failed := map[string]bool{}
	for _, f := range res.Failed {
		failed[f.Unit] = true
		doc.UnreadableUnits = append(doc.UnreadableUnits, UnreadableUnit{Unit: f.Unit, Error: p.text(f.Err.Error()), DependenciesKnown: f.DepsKnown()})
	}
	sort.Slice(doc.UnreadableUnits, func(i, j int) bool { return doc.UnreadableUnits[i].Unit < doc.UnreadableUnits[j].Unit })

	units := append([]string(nil), res.Units...)
	sort.Strings(units)
	for _, u := range units {
		s := res.Sources[u]
		doc.Units = append(doc.Units, Unit{Name: u, Readable: !failed[u], Source: p.source(s.Source), SourceDir: p.path(s.Dir), SourceNote: p.text(s.Note)})
	}
	for _, d := range g.UnitDependencies() {
		doc.UnitDependencies = append(doc.UnitDependencies, UnitDependency{Dependent: d.Dependent, Dependency: d.Dependency, OrderingOnly: d.Ordering})
	}
	for _, w := range g.Widenings() {
		doc.Widenings = append(doc.Widenings, Widening{At: w.At.String(), Why: p.text(w.Why), ReachesNodes: w.Into})
	}
	for _, m := range res.Missing {
		doc.NotRead = append(doc.NotRead, p.text(m))
	}
	sort.Strings(doc.NotRead)

	if opts.UnitsOnly {
		doc.Level = "unit"
		return doc
	}

	calls := map[graph.ID]hclread.Call{}
	for _, c := range res.Calls {
		calls[c.ID] = c
	}
	nodes := []Node{}
	for _, n := range g.Nodes(nil) {
		nodes = append(nodes, node(n, calls, p))
	}
	edges := []Edge{}
	for _, e := range g.Edges() {
		rs := make([]string, len(e.Reasons))
		for i, r := range e.Reasons {
			rs[i] = string(r)
		}
		edges = append(edges, Edge{Dependency: e.Dependency.String(), Dependent: e.Dependent.String(), Reasons: rs})
	}
	unresolved := []Unresolved{}
	for id, refs := range g.Unresolved() {
		unresolved = append(unresolved, Unresolved{Node: id.String(), References: uniqueSorted(refs)})
	}
	sort.Slice(unresolved, func(i, j int) bool { return unresolved[i].Node < unresolved[j].Node })
	doc.Nodes, doc.Edges, doc.Unresolved = &nodes, &edges, &unresolved
	return doc
}

func node(n graph.Node, calls map[graph.ID]hclread.Call, p paths) Node {
	out := Node{ID: n.ID.String(), Unit: n.ID.Unit, Module: n.ID.Module, Ref: n.ID.Ref, Kind: string(n.Kind), Layer: "terraform", Pos: p.pos(n.Pos)}
	switch n.ID.Module {
	case "terragrunt":
		out.Layer = "terragrunt"
	case "stack":
		out.Layer = "stack"
	}
	switch {
	case n.ID.Module == "" && n.ID.Ref == tgread.Unreadable:
		// Its position is the error, which unreadable_units carries.
		out.Kind, out.Placeholder, out.Pos = "placeholder", "unreadable_unit", ""
		return out
	case n.ID.Ref == hclread.UnreadConfig:
		out.Kind, out.Placeholder = "placeholder", "unread_config"
		return out
	}
	switch n.Kind {
	case graph.Resource, graph.Data:
		t := strings.TrimPrefix(n.ID.Ref, "data.")
		t, _, _ = strings.Cut(t, ".")
		out.Type = t
		out.ProviderPrefix, _, _ = strings.Cut(t, "_")
	case graph.ModuleCall:
		if c, ok := calls[n.ID]; ok {
			out.Source, out.SourceDir = c.Source, p.path(c.Dir)
		}
	}
	return out
}

func uniqueSorted(ss []string) []string {
	out := append([]string(nil), ss...)
	sort.Strings(out)
	k := 0
	for i, s := range out {
		if i == 0 || s != out[k-1] {
			out[k] = s
			k++
		}
	}
	return out[:k]
}

// paths writes file system paths relative to the tree ("../modules/vpc" for one beside it), so
// the export does not depend on where the tree is checked out.
type paths struct{ base string }

func (p paths) path(s string) string {
	if s == "" || !filepath.IsAbs(s) {
		return filepath.ToSlash(s)
	}
	r, err := filepath.Rel(p.base, s)
	if err != nil {
		return filepath.ToSlash(s)
	}
	return filepath.ToSlash(r)
}

// source rewrites a terraform.source that evaluated to an absolute path (get_repo_root(),
// find_in_parent_folders()): the directory part becomes relative and "//subdir" is kept.
// Any other source is returned as written.
func (p paths) source(s string) string {
	if !filepath.IsAbs(s) {
		return s
	}
	dir, rest := s, ""
	if i := strings.Index(s, "//"); i >= 0 {
		dir, rest = s[:i], s[i:]
	}
	return p.path(dir) + rest
}

// pos handles "file:line" as well as a bare path.
func (p paths) pos(s string) string {
	if i := strings.LastIndex(s, ":"); i > 0 && isDigits(s[i+1:]) {
		return p.path(s[:i]) + s[i:]
	}
	return p.path(s)
}

// text makes paths under the tree relative inside a message (an error, a widening's reason).
// A message is free text: a path outside the tree stays as the reader wrote it.
func (p paths) text(s string) string {
	s = strings.ReplaceAll(s, p.base+string(filepath.Separator), "")
	return filepath.ToSlash(s)
}

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// Write encodes doc as indented JSON, without HTML escaping ("<-" stays readable).
func Write(w io.Writer, doc Document) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	return enc.Encode(doc)
}
