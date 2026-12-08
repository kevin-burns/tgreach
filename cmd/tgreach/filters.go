package main

import (
	"fmt"
	"sort"
	"strings"

	"github.com/kevin-burns/tgreach/internal/graph"
)

// filtersFile renders a selection as a Terragrunt filters file (`run --all --filters-file F`):
// one wrapped path expression per unit, relative to the live directory, `#` comments for the
// reasons. The changed units are always listed first, so the file is never empty (an empty
// filter set would select everything). Paths with glob or wrapper characters are refused:
// Terragrunt documents no escape for them.
func filtersFile(title string, changed []string, sel graph.Selection) (string, error) {
	if len(changed) == 0 {
		return "", fmt.Errorf("no changed unit")
	}
	var b strings.Builder
	line := func(u string) error {
		if strings.ContainsAny(u, "*?[]{}\n") || strings.HasPrefix(u, "!") {
			return fmt.Errorf("unit path %q cannot be written as a filter expression", u)
		}
		fmt.Fprintf(&b, "{./%s}\n", u)
		return nil
	}
	fmt.Fprintf(&b, "# %s\n", strings.ReplaceAll(title, "\n", " "))
	fmt.Fprintln(&b, "# changed")
	for _, u := range changed {
		if err := line(u); err != nil {
			return "", err
		}
	}
	aff := append([]string{}, sel.Affected...)
	sort.Strings(aff)
	if len(aff) > 0 {
		fmt.Fprintln(&b, "# reached through data edges")
	}
	for _, u := range aff {
		if err := line(u); err != nil {
			return "", err
		}
	}
	var kept []string
	for u := range sel.Kept {
		kept = append(kept, u)
	}
	sort.Strings(kept)
	for _, u := range kept {
		fmt.Fprintf(&b, "# kept: %s\n", strings.ReplaceAll(sel.Kept[u], "\n", " "))
		if err := line(u); err != nil {
			return "", err
		}
	}
	return b.String(), nil
}
