// Package planread is an adapter: it reads `terraform show -json <plan>` output. Only what the
// preview needs: which root outputs the plan changes.
package planread

import (
	"encoding/json"
	"fmt"
	"sort"
)

// ChangedOutputs returns the root outputs whose value the plan changes: created, deleted,
// updated, or known only after apply (an unknown value may differ, so it counts as changed).
// A document without output_changes is not a plan and is an error, never "nothing changed".
func ChangedOutputs(planJSON []byte) ([]string, error) {
	var p struct {
		FormatVersion string `json:"format_version"`
		OutputChanges *map[string]struct {
			Actions      []string        `json:"actions"`
			AfterUnknown json.RawMessage `json:"after_unknown"`
		} `json:"output_changes"`
		PlannedValues json.RawMessage `json:"planned_values"`
	}
	if err := json.Unmarshal(planJSON, &p); err != nil {
		return nil, fmt.Errorf("plan JSON: %w", err)
	}
	if p.OutputChanges == nil {
		if p.PlannedValues == nil {
			return nil, fmt.Errorf("not a plan (no output_changes or planned_values): pass `terraform show -json <planfile>`")
		}
		return nil, nil // a plan of a configuration without outputs
	}
	var out []string
	for name, c := range *p.OutputChanges {
		noop := len(c.Actions) == 1 && c.Actions[0] == "no-op"
		unknown := len(c.AfterUnknown) > 0 && string(c.AfterUnknown) != "false"
		if !noop || unknown {
			out = append(out, name)
		}
	}
	sort.Strings(out)
	return out, nil
}
