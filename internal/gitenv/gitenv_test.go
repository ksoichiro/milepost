package gitenv

import (
	"os"
	"slices"
	"testing"
)

func TestEnvironDefaultsToProcessEnvironment(t *testing.T) {
	t.Setenv("MILEPOST_GITENV_TEST", "process")
	if got := Environ(); !slices.Contains(got, "MILEPOST_GITENV_TEST=process") {
		t.Errorf("Environ() lacks the process variable: %v", got)
	}
}

func TestSetReplacesBaseAndNilRestores(t *testing.T) {
	t.Setenv("MILEPOST_GITENV_TEST", "process")
	t.Cleanup(func() { Set(nil) })
	Set([]string{"PATH=/login/bin", "HOME=/home/o"})
	got := Environ()
	if !slices.Equal(got, []string{"PATH=/login/bin", "HOME=/home/o"}) {
		t.Fatalf("Environ() = %v", got)
	}
	// Callers append to the result; that must not reach the stored base.
	_ = append(got[:1], "X=1")
	if again := Environ(); again[1] != "HOME=/home/o" {
		t.Errorf("stored base changed through a returned slice: %v", again)
	}
	Set(nil)
	if got := Environ(); !slices.Equal(got, os.Environ()) {
		t.Errorf("after Set(nil), Environ() = %v, want the process environment", got)
	}
}
