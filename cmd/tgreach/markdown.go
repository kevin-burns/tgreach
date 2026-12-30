package main

import (
	"fmt"
	"sort"
	"strings"
)

// commentMarker opens every comment, so a workflow can find and update the previous one
// instead of adding a new comment on every push.
const commentMarker = "<!-- tgreach -->"

// maxCommentBytes stays under GitHub's comment limit (65,536 characters; a byte count is
// never smaller than the character count).
const maxCommentBytes = 65000

// comment is what a PR comment shows, for either command.
type comment struct {
	Title      string              // after "tgreach: "; may contain code spans
	Changes    string              // label for Changed: "Outputs changing", "Changed units"
	Changed    []string            // outputs (affected) or units (blast) that changed
	Removed    []string            // blocks removed (blast --since)
	Affected   []string            // units downstream of the change
	Kept       []keptUnit          // units that cannot be ruled out, with a reason each
	Unreadable []string            // units that could not be read: the result is incomplete
	Opaque     int                 // configuration parts read as one opaque node
	Unchecked  []string            // "unit: note": module versions read without being checked
	Widenings  []string            // values that widen to everything they could reach
	Resources  map[string][]string // blast: resources in the blast, per unit
	Dependents []string            // every unit that depends on the change in the dependency graph
}

// Exit codes for --exit-code (1 and 2 are errors and usage; 3 is blast --filters with no change).
const (
	exitClean      = 0 // no change, or nothing downstream and nothing unreadable
	exitDownstream = 4 // units downstream, every one accounted for
	exitUnsure     = 5 // some units cannot be ruled out, or could not be read
)

// resultCode is the --exit-code for c.
func resultCode(c comment) int {
	switch {
	case len(c.Changed)+len(c.Removed) == 0:
		return exitClean
	case len(c.Kept)+len(c.Unreadable) > 0:
		return exitUnsure
	case len(c.Affected) > 0:
		return exitDownstream
	}
	return exitClean
}

// markdownComment renders c as GitHub-flavoured markdown. Bad news (unreadable units) comes
// first; long lists are cut to fit a comment, and the cut is stated.
func markdownComment(c comment) string {
	footer := "\n_" + advisory + "_\n"
	w := &budget{left: maxCommentBytes - len(footer)}
	w.line(commentMarker)
	w.line("### tgreach: " + c.Title)
	w.line("")
	if n := len(c.Unreadable); n > 0 {
		w.line("> [!WARNING]")
		w.line(fmt.Sprintf("> %s could not be read; anything that flows through %s is missing from this preview.", count(n, "unit"), pick(n, "it", "them")))
		w.line("")
	}
	if c.Opaque > 0 {
		w.line("> [!NOTE]")
		w.line(fmt.Sprintf("> %s of the configuration (missing local module sources, .tf.json/.tofu files) %s read as one opaque node each.", count(c.Opaque, "part"), pick(c.Opaque, "is", "are")))
		w.line("")
	}
	if n := len(c.Unchecked); n > 0 {
		w.line("> [!NOTE]")
		w.line(fmt.Sprintf("> %s read a registry module from a `--source-map` directory without checking its version.", count(n, "unit")))
		w.line("")
	}
	if len(c.Changed)+len(c.Removed) == 0 {
		w.line("**No configuration change.**")
	} else if len(c.Affected)+len(c.Kept) == 0 && len(c.Unreadable) == 0 {
		w.line("**Nothing downstream.** No other unit consumes what changed.")
	} else {
		s := fmt.Sprintf("**%s downstream**", count(len(c.Affected), "unit"))
		if len(c.Kept) > 0 {
			s += fmt.Sprintf(" · %d more cannot be ruled out", len(c.Kept))
		}
		w.line(s)
		if n := len(c.Dependents); n > 0 {
			in := map[string]bool{}
			for _, u := range c.Affected {
				in[u] = true
			}
			for _, k := range c.Kept {
				in[k.Unit] = true
			}
			var out []string
			for _, u := range sorted(c.Dependents) {
				if !in[u] {
					out = append(out, u)
				}
			}
			s := fmt.Sprintf("Of the %d units that depend on the change, tgreach leaves none out.", n)
			if len(out) > 0 {
				names := codes(out)
				if len(out) > 10 {
					names = codes(out[:10]) + ", …"
				}
				s = fmt.Sprintf("Of the %d units that depend on the change, tgreach leaves out %d (%s): they consume nothing that changed. A run by the dependency graph (`run --all` with dependents) would plan all %d.", n, len(out), names, n)
			}
			w.line("")
			w.line(s)
		}
	}
	w.line("")
	if len(c.Changed) > 0 {
		w.line(fmt.Sprintf("**%s:** %s", c.Changes, codes(c.Changed)))
		w.line("")
	}
	if len(c.Removed) > 0 {
		w.line(fmt.Sprintf("**Removed:** %s", codes(c.Removed)))
		w.line("")
	}
	if len(c.Affected) > 0 {
		w.line(fmt.Sprintf("#### Downstream (%d)", len(c.Affected)))
		w.list(sorted(c.Affected), func(u string) string { return "- " + code(u) })
		w.line("")
	}
	if len(c.Kept) > 0 {
		w.line(fmt.Sprintf("#### Cannot be ruled out (%d)", len(c.Kept)))
		w.line("| Unit | Why |")
		w.line("| --- | --- |")
		kept := append([]keptUnit{}, c.Kept...)
		sort.Slice(kept, func(i, j int) bool { return kept[i].Unit < kept[j].Unit })
		var rows []string
		for _, k := range kept {
			rows = append(rows, "| "+code(k.Unit)+" | "+cell(k.Reason)+" |")
		}
		w.list(rows, func(r string) string { return r })
		w.line("")
	}
	if len(c.Unreadable) > 0 {
		w.details(fmt.Sprintf("Units that could not be read (%d)", len(c.Unreadable)), sorted(c.Unreadable), func(u string) string { return "- " + code(u) })
	}
	if len(c.Resources) > 0 {
		var units []string
		n := 0
		for u, rs := range c.Resources {
			units = append(units, u)
			n += len(rs)
		}
		sort.Strings(units)
		var rows []string
		for _, u := range units {
			rows = append(rows, "- "+code(u)+": "+codes(c.Resources[u]))
		}
		w.details(fmt.Sprintf("Resources in the blast (%d)", n), rows, func(r string) string { return r })
	}
	if len(c.Widenings) > 0 {
		w.details(fmt.Sprintf("Values widened to everything they could reach (%d)", len(c.Widenings)), c.Widenings, func(s string) string { return "- " + oneLine(s) })
	}
	return w.String() + footer
}

// budget writes lines until the byte budget runs out, then counts what it could not show.
type budget struct {
	b    strings.Builder
	left int
}

// line always writes: headings and counts are short, and they matter most.
func (w *budget) line(s string) {
	w.b.WriteString(s + "\n")
	w.left -= len(s) + 1
}

// list writes items while they fit. It keeps room for the notes that say how many were cut
// and for the headings and closing tags of the sections after it (each well under 200 bytes).
func (w *budget) list(items []string, f func(string) string) {
	const reserve = 2048
	for i, it := range items {
		s := f(it)
		if len(s)+1 > w.left-reserve {
			w.line(fmt.Sprintf("_… %d more not shown (the comment is full); run tgreach with --json for the whole list._", len(items)-i))
			return
		}
		w.line(s)
	}
}

func (w *budget) details(summary string, items []string, f func(string) string) {
	w.line("<details><summary>" + summary + "</summary>")
	w.line("")
	w.list(items, f)
	w.line("")
	w.line("</details>")
	w.line("")
}

func (w *budget) String() string { return w.b.String() }

// code renders s as one inline code span, whatever it contains.
func code(s string) string {
	s = oneLine(s)
	if strings.Contains(s, "`") {
		return "`` " + s + " ``"
	}
	return "`" + s + "`"
}

func codes(ss []string) string {
	out := make([]string, len(ss))
	for i, s := range ss {
		out[i] = code(s)
	}
	return strings.Join(out, ", ")
}

// cell makes s safe inside a table cell.
func cell(s string) string { return strings.ReplaceAll(oneLine(s), "|", `\|`) }

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

func sorted(ss []string) []string {
	out := append([]string{}, ss...)
	sort.Strings(out)
	return out
}

func count(n int, noun string) string { return fmt.Sprintf("%d %s", n, pick(n, noun, noun+"s")) }

func pick(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}
