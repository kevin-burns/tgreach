package main

import (
	"strings"
	"testing"

	"github.com/kevin-burns/tgreach/internal/graph"
)

func TestFiltersFile(t *testing.T) {
	sel := graph.Selection{Affected: []string{"b/y", "a/x"}, Kept: map[string]string{"c/z": "ordering-only dependency on net/vpc"}}
	got, err := filtersFile("preview of net/vpc", []string{"net/vpc"}, sel)
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, l := range strings.Split(got, "\n") {
		if l != "" && !strings.HasPrefix(l, "#") {
			paths = append(paths, l)
		}
	}
	want := []string{"{./net/vpc}", "{./a/x}", "{./b/y}", "{./c/z}"}
	if strings.Join(paths, " ") != strings.Join(want, " ") {
		t.Errorf("paths = %v, want %v\n%s", paths, want, got)
	}
	if !strings.Contains(got, "# kept: ordering-only dependency on net/vpc\n{./c/z}") {
		t.Errorf("kept unit without its reason:\n%s", got)
	}
	if _, err := filtersFile("t", nil, sel); err == nil {
		t.Error("no changed unit accepted (an empty filters file selects everything)")
	}
	// Characters a path expression would read as a glob or as the end of the wrapper.
	for _, bad := range []string{"a/*", "a/b?", "a/[x]", "a/{x}", "a\nb", "!a"} {
		if _, err := filtersFile("t", []string{bad}, graph.Selection{}); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}
