package model

import (
	"strings"
	"testing"
)

func TestWorkKindPresetsAreValid(t *testing.T) {
	seen := map[string]bool{}
	for _, p := range WorkKindPresets {
		if _, err := NormalizeWorkKind(CreateWorkKindInput(p)); err != nil {
			t.Errorf("preset %s: %v", p.Name, err)
		}
		if seen[p.Name] {
			t.Errorf("preset %s twice", p.Name)
		}
		seen[p.Name] = true
	}
	for _, name := range []string{"review", "review-fix", "decision"} {
		if _, ok := WorkKindPresetNamed(name); !ok {
			t.Errorf("no preset %s", name)
		}
	}
}

func TestDecisionPresetRecordsInMilepostOnly(t *testing.T) {
	p, ok := WorkKindPresetNamed("decision")
	if !ok {
		t.Fatal("no preset decision")
	}
	for _, want := range []string{"comment", "summary", "search_tasks", "Decision (source:", "design document"} {
		if !strings.Contains(p.AgentInstructions, want) {
			t.Errorf("agent instructions lack %q:\n%s", want, p.AgentInstructions)
		}
	}
	if !strings.Contains(p.RefineInstructions, "implementation plan") {
		t.Errorf("refine instructions do not rule out an implementation plan:\n%s", p.RefineInstructions)
	}
}

func TestOnlyDecisionPresetSkipsAutoStart(t *testing.T) {
	for _, p := range WorkKindPresets {
		if want := p.Name == "decision"; p.SkipAutoStart != want {
			t.Errorf("preset %s SkipAutoStart = %v, want %v", p.Name, p.SkipAutoStart, want)
		}
	}
}
