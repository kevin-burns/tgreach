package planread

import (
	"os"
	"strings"
	"testing"
)

func TestChangedOutputs(t *testing.T) {
	b, err := os.ReadFile("testdata/plan.json")
	if err != nil {
		t.Fatal(err)
	}
	got, err := ChangedOutputs(b)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got, ",") != "added,edited,gone,unknown" {
		t.Errorf("changed outputs = %v", got)
	}
}

func TestNotAPlan(t *testing.T) {
	if _, err := ChangedOutputs([]byte(`{"format_version":"1.0","values":{}}`)); err == nil {
		t.Error("state JSON (no output_changes key) must be rejected, not read as 'nothing changed'")
	}
}
