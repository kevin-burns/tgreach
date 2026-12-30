package main

import (
	"fmt"
	"strings"
	"testing"
)

func TestMarkdownComment(t *testing.T) {
	c := comment{
		Title:      "downstream of `net/vpc`",
		Changes:    "Outputs changing",
		Changed:    []string{"vpc_id", "subnet_ids"},
		Affected:   []string{"app/web", "app/db"},
		Kept:       []keptUnit{{Unit: "ops/dns", Reason: "ordering-only dependency on net/vpc | via mock"}},
		Unreadable: []string{"legacy/x"},
		Widenings:  []string{"app/web: env_vars"},
	}
	got := markdownComment(c)
	if !strings.HasPrefix(got, commentMarker+"\n") {
		t.Errorf("comment does not start with the marker a workflow finds it by:\n%s", got)
	}
	warn, aff := strings.Index(got, "could not be read"), strings.Index(got, "`app/db`")
	if warn < 0 || aff < 0 || warn > aff {
		t.Errorf("unreadable warning must come before the units (bad news first):\n%s", got)
	}
	for _, w := range []string{"`legacy/x`", "`vpc_id`", "`subnet_ids`", "`app/web`", "`ops/dns`", `via mock`, "app/web: env_vars", advisory} {
		if !strings.Contains(got, w) {
			t.Errorf("comment lacks %q:\n%s", w, got)
		}
	}
	if !strings.Contains(got, `net/vpc \| via mock`) {
		t.Errorf("a | in a reason breaks the table row:\n%s", got)
	}
	if strings.Index(got, "`app/db`") > strings.Index(got, "`app/web`") {
		t.Errorf("units not sorted:\n%s", got)
	}
}

func TestMarkdownNothingDownstream(t *testing.T) {
	got := markdownComment(comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}})
	if !strings.Contains(got, "Nothing downstream") {
		t.Errorf("an empty result must say so, not show empty sections:\n%s", got)
	}
	if strings.Contains(got, "could not be read") || strings.Contains(got, "| Unit |") {
		t.Errorf("empty sections rendered:\n%s", got)
	}
	// Unreadable units mean the empty result is not a clean one.
	got = markdownComment(comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}, Unreadable: []string{"u"}})
	if strings.Contains(got, "Nothing downstream") {
		t.Errorf("'nothing downstream' claimed with an unreadable unit:\n%s", got)
	}
}

func TestMarkdownAgainstTheDependencyGraph(t *testing.T) {
	c := comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}, Affected: []string{"b", "c"},
		Kept: []keptUnit{{Unit: "d", Reason: "r"}}, Dependents: []string{"b", "c", "d", "e", "f"}}
	got := markdownComment(c)
	if !strings.Contains(got, "Of the 5 units that depend on the change, tgreach leaves out 2 (`e`, `f`)") {
		t.Errorf("comparison with the dependency graph missing or wrong:\n%s", got)
	}
	c.Dependents = []string{"b", "c", "d"}
	if got := markdownComment(c); !strings.Contains(got, "leaves none out") {
		t.Errorf("no saving must be stated too:\n%s", got)
	}
}

func TestResultCode(t *testing.T) {
	for _, tc := range []struct {
		c    comment
		want int
	}{
		{comment{}, exitClean},
		{comment{Changed: []string{"a"}}, exitClean},
		{comment{Changed: []string{"a"}, Affected: []string{"b"}}, exitDownstream},
		{comment{Changed: []string{"a"}, Affected: []string{"b"}, Kept: []keptUnit{{Unit: "c"}}}, exitUnsure},
		{comment{Changed: []string{"a"}, Unreadable: []string{"u"}}, exitUnsure},
		{comment{Unreadable: []string{"u"}}, exitClean}, // nothing changed: nothing can flow through u
	} {
		if got := resultCode(tc.c); got != tc.want {
			t.Errorf("resultCode(%+v) = %d, want %d", tc.c, got, tc.want)
		}
	}
}

func TestMarkdownNoChange(t *testing.T) {
	got := markdownComment(comment{Title: "t", Changes: "Changed units"})
	if !strings.Contains(got, "No configuration change") || strings.Contains(got, "Nothing downstream") {
		t.Errorf("no change must say so, not 'nothing downstream':\n%s", got)
	}
}

func TestMarkdownFitsAGitHubComment(t *testing.T) {
	var many []string
	for i := 0; i < 5000; i++ {
		many = append(many, fmt.Sprintf("estate/region-%04d/some/fairly/deep/unit/path", i))
	}
	got := markdownComment(comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}, Affected: many, Unreadable: many})
	if len(got) > maxCommentBytes {
		t.Errorf("comment is %d bytes; GitHub rejects over %d", len(got), maxCommentBytes)
	}
	if !strings.Contains(got, "not shown") {
		t.Errorf("truncation is silent:\n%s", got[len(got)-500:])
	}
	if !strings.Contains(got, "5000 units could not be read") {
		t.Errorf("the unreadable count must survive truncation")
	}
	if !strings.HasSuffix(strings.TrimSpace(got), advisory+"_") {
		t.Errorf("advisory footer lost to truncation:\n%s", got[len(got)-300:])
	}
}

func TestCodeSpan(t *testing.T) {
	for in, want := range map[string]string{"a/b": "`a/b`", "a`b": "`` a`b ``", "a\nb": "`a b`"} {
		if got := code(in); got != want {
			t.Errorf("code(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCommentSaysWhenAModuleVersionWasNotChecked(t *testing.T) {
	got := markdownComment(comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}, Unchecked: []string{"a: version 0.5.0 not checked: read from the --source-map directory as it is"}})
	if !strings.Contains(got, "1 unit read a registry module from a `--source-map` directory without checking its version") {
		t.Errorf("no note for an unchecked version:\n%s", got)
	}
	if strings.Contains(markdownComment(comment{Title: "t", Changes: "Changed units", Changed: []string{"a"}}), "without checking its version") {
		t.Error("the note appears with nothing unchecked")
	}
}
