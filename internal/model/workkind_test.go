package model

import "testing"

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
	for _, name := range []string{"review", "review-fix"} {
		if _, ok := WorkKindPresetNamed(name); !ok {
			t.Errorf("no preset %s", name)
		}
	}
}
