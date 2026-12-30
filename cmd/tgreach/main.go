// Command tgreach reports what a change reaches across a Terragrunt live tree.
//
//	tgreach blast --live <dir> --seed <unit:ref> [--seed ...] [--json]
//	tgreach stats --live <dir>
//	  --source-map REPO=DIR (repeatable) maps a remote source repository to a local clone
//	tgreach blast --live|--root <dir> --since <rev>   (seeds = what changed since a git
//	  revision: blocks whose content changed, added blocks; removed blocks are listed)
//	tgreach affected --live <dir> --unit <unit> --plan <plan.json> [--json | --filters]
//	  (which downstream units consume the outputs that the unit's plan changes;
//	   plan.json = `terraform show -json <planfile>` of that unit)
//	tgreach reach --live|--root <dir> [--all-kinds]   (JSON: every resource/data address -> its blast, for oracles)
//	tgreach blast|stats --root <dir> ...   (one Terraform root module, unit name "root")
//	tgreach graph --live|--root <dir> --json [--units-only]   (the whole graph, schema in
//	  docs/graph-json.md, for tools that draw or query it)
//
// A seed is a node as the report prints it, e.g. network:var.subnets or
// app:module.subnet.aws_subnet.this. The output is ADVISORY: references carried by values
// (lookups by name or tag, SSM, constructed ARNs), external code (run_cmd, hooks,
// provisioners) and drift are not modelled.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/kevin-burns/tgreach/internal/gitrev"
	"github.com/kevin-burns/tgreach/internal/graph"
	"github.com/kevin-burns/tgreach/internal/graphjson"
	"github.com/kevin-burns/tgreach/internal/planread"
	"github.com/kevin-burns/tgreach/internal/tgread"

	"github.com/kevin-burns/tgreach/internal/fsread"
)

type seeds []string

func (s *seeds) String() string     { return strings.Join(*s, ",") }
func (s *seeds) Set(v string) error { *s = append(*s, v); return nil }

type unitReport struct {
	Resources []string `json:"resources"` // config addresses (resources and data) in the blast
	Targets   []string `json:"targets"`   // -target candidates: resources + moved.from, data excluded
}

type report struct {
	Seeds      []string              `json:"seeds"`
	Units      map[string]unitReport `json:"units"`
	Widenings  []string              `json:"widenings"`
	Unresolved int                   `json:"unresolved_references"`
	Unreadable []string              `json:"unreadable_units"`  // blast through these is unknown
	Removed    []string              `json:"removed,omitempty"` // blocks gone since --since (destroy/forget)
	// Kept: units the blast does not reach but that cannot be ruled out (ordering-only
	// dependents, unreadable units, anything downstream of those), with the reason.
	Kept     []keptUnit `json:"kept_units"`
	Advisory string     `json:"advisory"`
}

type keptUnit struct {
	Unit   string `json:"unit"`
	Reason string `json:"reason"`
}

func keptList(k map[string]string) []keptUnit {
	out := []keptUnit{}
	for u, why := range k {
		out = append(out, keptUnit{u, why})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Unit < out[j].Unit })
	return out
}

const advisory = "advisory: value-coupled references, external code and drift are not modelled"

// exitWith is the --exit-code result; main exits with it after run's deferred cleanups ran.
var exitWith = 0

func main() {
	run()
	os.Exit(exitWith)
}

// version is set at release build time: -ldflags "-X main.version=v0.1.0".
var version = "dev"

func run() {
	if len(os.Args) == 2 && (os.Args[1] == "version" || os.Args[1] == "--version") {
		fmt.Println("tgreach", version)
		return
	}
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: tgreach affected|blast|graph|stats|reach|version [flags]; see the README")
		os.Exit(2)
	}
	fs := flag.NewFlagSet(os.Args[1], flag.ExitOnError)
	live := fs.String("live", ".", "Terragrunt live directory")
	root := fs.String("root", "", "a single Terraform root module instead of a live tree (unit \"root\")")
	asJSON := fs.Bool("json", false, "JSON output")
	var ss, maps seeds
	fs.Var(&maps, "source-map", "REPO=DIR: read a remote repository or registry module (NAMESPACE/NAME/PROVIDER) from a local directory (repeatable)")
	fs.Var(&ss, "seed", "seed node, unit:ref (repeatable)")
	since := fs.String("since", "", "git revision: seed with what changed between it and the working tree")
	until := fs.String("until", "", "with --since: compare against this revision instead of the working tree")
	unitFlag := fs.String("unit", "", "affected: the unit whose plan is given")
	planFlag := fs.String("plan", "", "affected: `terraform show -json` of the unit's plan")
	allOutputs := fs.Bool("all-outputs", false, "affected: treat every root output of the unit as changed (no plan)")
	asFilters := fs.Bool("filters", false, "affected, blast: print a Terragrunt filters file (run --all --filters-file F) instead of text")
	asMarkdown := fs.Bool("markdown", false, "affected, blast: print a GitHub PR comment (markdown) instead of text")
	exitCode := fs.Bool("exit-code", false, "affected, blast: exit 0 when nothing is downstream, 4 when units are, 5 when some cannot be ruled out or read")
	allKinds := fs.Bool("all-kinds", false, "reach: every node (variables, locals, outputs, providers...), not only resources and data")
	unitsOnly := fs.Bool("units-only", false, "graph: units and their dependencies only, no nodes or edges")
	_ = fs.Parse(os.Args[2:])

	opts := tgread.Options{SourceMap: map[string]string{}, Checkout: readCheckout}
	for _, m := range maps {
		k, v, ok := strings.Cut(m, "=")
		if !ok {
			fmt.Fprintln(os.Stderr, "error: --source-map wants REPO=DIR, got", m)
			os.Exit(2)
		}
		opts.SourceMap[k] = v
	}
	dir := *live
	if *root != "" {
		dir = *root
	}
	if os.Args[1] == "graph" {
		if !*asJSON {
			fmt.Fprintln(os.Stderr, "error: graph writes JSON only: pass --json")
			os.Exit(2)
		}
		if *since != "" || *until != "" {
			fmt.Fprintln(os.Stderr, "error: graph exports one tree: --since and --until do not apply")
			os.Exit(2)
		}
	}
	newDir := dir
	if *until != "" {
		if *since == "" {
			fmt.Fprintln(os.Stderr, "error: --until needs --since")
			os.Exit(2)
		}
		d, cleanup, err := gitrev.Checkout(dir, *until)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		defer cleanup()
		newDir = d
	}
	g, res, err := load(*root != "", newDir, opts)
	if err != nil {
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	var change graph.Change
	if *since != "" {
		oldDir, cleanup, err := gitrev.Checkout(dir, *since)
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
		old, _, err := load(*root != "", oldDir, opts)
		cleanup()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error: reading", *since+":", err)
			os.Exit(1)
		}
		change = graph.Changed(old, g)
		for _, id := range change.Seeds {
			ss = append(ss, id.String())
		}
	}
	switch os.Args[1] {
	case "graph":
		input := "live"
		if *root != "" {
			input = "root"
		}
		doc := graphjson.Build(g, res, graphjson.Options{Base: dir, Input: input, UnitsOnly: *unitsOnly, Version: version})
		if err := graphjson.Write(os.Stdout, doc); err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
			os.Exit(1)
		}
	case "stats":
		n := len(g.Nodes(nil))
		fmt.Printf("units %d (unreadable %d), nodes %d, edges %d, unresolved-referring nodes %d\n", len(res.Units), len(res.Failed), n, g.EdgeCount(), len(g.Unresolved()))
		known := 0
		for _, f := range res.Failed {
			if f.DepsKnown() {
				known++
			}
		}
		if len(res.Failed) > 0 {
			fmt.Printf("unreadable units with dependencies read: %d of %d\n", known, len(res.Failed))
		}
		for _, f := range res.Failed {
			deps := "dependencies unknown"
			if f.DepsKnown() {
				deps = "dependencies read"
			}
			fmt.Printf("  UNREADABLE %s (%s): %v\n", f.Unit, deps, f.Err)
		}
		for _, m := range res.Missing {
			fmt.Printf("  NOT READ (opaque) %s\n", m)
		}
		for _, n := range sourceNotes(res) {
			fmt.Printf("  NOT CHECKED %s\n", n)
		}
		for id, refs := range g.Unresolved() {
			fmt.Printf("  unresolved in %s: %v\n", id, refs)
		}
		// One line per place in the configuration: an included file is linted once per unit.
		type at struct{ pos, msg string }
		byAt := map[at][]string{}
		var order []at
		for _, w := range res.Warnings {
			k := at{w.Pos, w.Msg}
			if byAt[k] == nil {
				order = append(order, k)
			}
			byAt[k] = append(byAt[k], w.Unit)
		}
		for _, k := range order {
			us := byAt[k]
			who := strings.Join(us, ", ")
			if len(us) > 3 {
				who = fmt.Sprintf("%d units: %s, ...", len(us), strings.Join(us[:3], ", "))
			}
			fmt.Printf("  TERRAGRUNT WOULD REJECT %s: %s [%s]\n", k.pos, k.msg, who)
		}
	case "affected":
		var outs []string
		if *allOutputs {
			for _, n := range g.Nodes(func(n graph.Node) bool {
				return n.ID.Unit == *unitFlag && n.ID.Module == "" && n.Kind == graph.Output
			}) {
				outs = append(outs, strings.TrimPrefix(n.ID.Ref, "output."))
			}
			sort.Strings(outs)
		} else {
			b, err := fsread.Read(*planFlag, 1<<30) // a plan from `terraform show -json`; 1 GiB cap
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(2)
			}
			if outs, err = planread.ChangedOutputs(b); err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(2)
			}
		}
		var seedIDs []graph.ID
		for _, o := range outs {
			id := graph.ID{Unit: *unitFlag, Ref: "output." + o}
			if !g.Has(id) {
				fmt.Fprintf(os.Stderr, "error: %s is not an output of unit %q in the graph\n", id, *unitFlag)
				os.Exit(1)
			}
			seedIDs = append(seedIDs, id)
		}
		sel := g.Preview(*unitFlag, seedIDs)
		out := struct {
			Unit           string     `json:"unit"`
			ChangedOutputs []string   `json:"changed_outputs"`
			Affected       []string   `json:"affected_units"`
			Kept           []keptUnit `json:"kept_units"`
			Unreadable     []string   `json:"unreadable_units"`
			Widenings      []string   `json:"widenings"`
		}{Unit: *unitFlag, ChangedOutputs: outs, Affected: sel.Affected, Kept: keptList(sel.Kept)}
		for _, f := range res.Failed {
			out.Unreadable = append(out.Unreadable, f.Unit)
		}
		for _, w := range g.WideningsReaching(g.Blast(seedIDs)) {
			out.Widenings = append(out.Widenings, fmt.Sprintf("%s: %s", w.At, w.Why))
		}
		cm := comment{Title: "downstream of " + code(*unitFlag), Changes: "Outputs changing", Changed: outs,
			Affected: out.Affected, Kept: out.Kept, Unreadable: out.Unreadable, Widenings: out.Widenings,
			Dependents: g.Dependents([]string{*unitFlag}), Unchecked: sourceNotes(res)}
		defer finish(*exitCode, cm)
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(out)
			return
		}
		if *asMarkdown {
			fmt.Print(markdownComment(cm))
			return
		}
		if *asFilters {
			f, err := filtersFile(fmt.Sprintf("tgreach preview of %s; outputs changing: %s", *unitFlag, strings.Join(outs, ", ")), []string{*unitFlag}, sel)
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			if len(out.Unreadable) > 0 {
				fmt.Fprintf(os.Stderr, "WARNING: %d units could not be read (run `stats`)\n", len(out.Unreadable))
			}
			fmt.Print(f)
			return
		}
		fmt.Printf("%s: outputs changing: %s\n", out.Unit, strings.Join(outs, ", "))
		fmt.Printf("downstream units that consume them (%d): %s\n", len(out.Affected), strings.Join(out.Affected, ", "))
		if len(out.Kept) > 0 {
			fmt.Printf("also plan, cannot be ruled out (%d):\n", len(out.Kept))
			for _, k := range out.Kept {
				fmt.Printf("  %s: %s\n", k.Unit, k.Reason)
			}
		}
		for _, w := range out.Widenings {
			fmt.Println("widened:", w)
		}
		if len(out.Unreadable) > 0 {
			fmt.Printf("WARNING: %d units could not be read; their consumption is unknown: %s\n", len(out.Unreadable), strings.Join(out.Unreadable, ", "))
		}
		warnUnchecked(res)
		fmt.Println(advisory)
	case "reach":
		addr := func(id graph.ID) string {
			if id.Module != "" {
				return id.Unit + ":" + id.Module + "." + id.Ref
			}
			return id.Unit + ":" + id.Ref
		}
		isRes := func(n graph.Node) bool { return *allKinds || n.Kind == graph.Resource || n.Kind == graph.Data }
		out := map[string][]string{}
		for _, n := range g.Nodes(isRes) {
			var reached []string
			for _, id := range g.Blast([]graph.ID{n.ID}) {
				if m, _ := g.Node(id); isRes(m) {
					reached = append(reached, addr(id))
				}
			}
			out[addr(n.ID)] = reached
		}
		_ = json.NewEncoder(os.Stdout).Encode(out)
	case "blast":
		byName := map[string]graph.ID{}
		for _, n := range g.Nodes(nil) {
			byName[n.ID.String()] = n.ID
		}
		if *since != "" && len(ss) == 0 {
			fmt.Fprintf(os.Stderr, "no configuration change since %s\n", *since)
		}
		var seedIDs []graph.ID
		for _, s := range ss {
			id, ok := byName[s]
			if !ok {
				fmt.Fprintf(os.Stderr, "error: seed %q is not a node (try `stats`)\n", s)
				os.Exit(1)
			}
			seedIDs = append(seedIDs, id)
		}
		blast := g.Blast(seedIDs)
		rep := report{Seeds: ss, Units: map[string]unitReport{}, Unresolved: len(g.Unresolved()), Advisory: advisory}
		for _, id := range change.Removed {
			rep.Removed = append(rep.Removed, id.String())
		}
		for _, f := range res.Failed {
			rep.Unreadable = append(rep.Unreadable, f.Unit)
		}
		movedFrom := map[string]string{}
		for _, m := range res.Moved {
			if m.Module == "" {
				movedFrom[m.Unit+":"+m.To] = m.From
			}
		}
		for _, id := range blast {
			n, _ := g.Node(id)
			if n.Kind != graph.Resource && n.Kind != graph.Data {
				continue
			}
			addr := id.Ref
			if id.Module != "" {
				addr = id.Module + "." + id.Ref
			}
			ur := rep.Units[id.Unit]
			ur.Resources = append(ur.Resources, addr)
			if n.Kind == graph.Resource {
				ur.Targets = append(ur.Targets, addr)
				if from, ok := movedFrom[id.String()]; ok {
					ur.Targets = append(ur.Targets, from)
				}
			}
			rep.Units[id.Unit] = ur
		}
		for _, w := range g.WideningsReaching(blast) {
			rep.Widenings = append(rep.Widenings, fmt.Sprintf("%s: %s (%d nodes)", w.At, w.Why, w.Into))
		}
		// The floor: a unit the blast reaches through no data edge may still be affected.
		inBlast := map[string]bool{}
		for _, id := range append(append([]graph.ID{}, seedIDs...), blast...) {
			inBlast[id.Unit] = true
		}
		for _, id := range change.Removed {
			inBlast[id.Unit] = true
		}
		var seedUnits, reached []string
		seedSet := map[string]bool{}
		for _, id := range seedIDs {
			seedSet[id.Unit] = true
		}
		for _, id := range change.Removed {
			seedSet[id.Unit] = true
		}
		for u := range inBlast {
			if seedSet[u] {
				seedUnits = append(seedUnits, u)
			} else {
				reached = append(reached, u)
			}
		}
		sort.Strings(seedUnits)
		sort.Strings(reached)
		kept := g.Kept(append(append([]string{}, seedUnits...), reached...))
		rep.Kept = keptList(kept)
		cm := comment{Changes: "Changed units", Changed: seedUnits, Removed: rep.Removed, Affected: reached, Kept: rep.Kept,
			Unreadable: rep.Unreadable, Opaque: len(res.Missing), Widenings: rep.Widenings, Dependents: g.Dependents(seedUnits), Unchecked: sourceNotes(res)}
		defer finish(*exitCode, cm)
		if *asFilters {
			if len(seedUnits) == 0 {
				fmt.Fprintln(os.Stderr, "no changed unit: no filters file written (an empty one would select everything)")
				os.Exit(3)
			}
			title := "tgreach blast"
			if *since != "" {
				title += " since " + *since
				if *until != "" {
					title += " until " + *until
				}
			}
			f, err := filtersFile(title, seedUnits, graph.Selection{Affected: reached, Kept: kept})
			if err != nil {
				fmt.Fprintln(os.Stderr, "error:", err)
				os.Exit(1)
			}
			if len(rep.Unreadable) > 0 {
				fmt.Fprintf(os.Stderr, "WARNING: %d units could not be read (run `stats`)\n", len(rep.Unreadable))
			}
			fmt.Print(f)
			return
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(rep)
			return
		}
		if *asMarkdown {
			title := "blast of " + code(dir)
			if *since != "" {
				title += " since " + code(*since)
				if *until != "" {
					title += " until " + code(*until)
				}
			}
			byUnit := map[string][]string{}
			for u, ur := range rep.Units {
				byUnit[u] = ur.Resources
			}
			cm.Title, cm.Resources = title, byUnit
			fmt.Print(markdownComment(cm))
			return
		}
		fmt.Printf("seeds: %s\n", strings.Join(ss, ", "))
		if len(rep.Removed) > 0 {
			fmt.Printf("removed since %s: %s\n", *since, strings.Join(rep.Removed, ", "))
		}
		names := make([]string, 0, len(rep.Units))
		for u := range rep.Units {
			names = append(names, u)
		}
		sort.Strings(names)
		for _, u := range names {
			fmt.Printf("[%s] %d in blast: %s\n", u, len(rep.Units[u].Resources), strings.Join(rep.Units[u].Resources, ", "))
		}
		if len(rep.Kept) > 0 {
			fmt.Printf("also plan, cannot be ruled out (%d):\n", len(rep.Kept))
			for _, k := range rep.Kept {
				fmt.Printf("  %s: %s\n", k.Unit, k.Reason)
			}
		}
		for _, w := range rep.Widenings {
			fmt.Println("widened:", w)
		}
		if len(res.Missing) > 0 {
			fmt.Printf("WARNING: %d parts of the configuration could not be read (local module sources that do not exist, .tf.json/.tofu files); each is one opaque node (run `stats`)\n", len(res.Missing))
		}
		if len(rep.Unreadable) > 0 {
			fmt.Printf("WARNING: %d units could not be read (run `stats`); anything that flows through them is missing from this report\n", len(rep.Unreadable))
		}
		warnUnchecked(res)
		fmt.Printf("unresolved references: %d nodes\n%s\n", rep.Unresolved, advisory)
	default:
		fmt.Fprintln(os.Stderr, "unknown command", os.Args[1])
		os.Exit(2)
	}
}

// finish records the --exit-code result when asked; main exits with it after the output and
// after run's other deferred cleanups (temporary checkouts) have run.
func finish(asked bool, c comment) {
	if asked {
		exitWith = resultCode(c)
	}
}

// load reads a live tree (Terragrunt) or a single root module into a new graph.
func load(isRoot bool, dir string, opts tgread.Options) (*graph.Graph, tgread.Result, error) {
	g := graph.New()
	if !isRoot {
		res, err := tgread.LoadWith(g, dir, opts)
		return g, res, err
	}
	res, err := tgread.LoadRoot(g, dir)
	return g, res, err
}

// readCheckout adapts gitrev to the reader's port.
func readCheckout(dir string) (tgread.Checkout, error) {
	h, err := gitrev.ReadHead(dir)
	return tgread.Checkout(h), err
}

// sourceNotes: "unit: note" for each unit whose source was resolved without checking
// something, e.g. a registry version read from a --source-map directory. Sorted.
func sourceNotes(res tgread.Result) []string {
	var out []string
	for u, s := range res.Sources {
		if s.Note != "" {
			out = append(out, u+": "+s.Note)
		}
	}
	sort.Strings(out)
	return out
}

func warnUnchecked(res tgread.Result) {
	if n := len(sourceNotes(res)); n > 0 {
		fmt.Printf("WARNING: %d units read a module version that was not checked (run `stats`)\n", n)
	}
}
