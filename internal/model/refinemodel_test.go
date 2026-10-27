package model

import (
	"strings"
	"testing"
)

func TestNormalizeRefineModel(t *testing.T) {
	ok := map[string]string{
		"opus":                   "opus",
		" sonnet ":               "sonnet",
		"claude-sonnet-5-5":      "claude-sonnet-5-5",
		"sonnet[1m]":             "sonnet[1m]",
		"":                       "",
		"  ":                     "",
		strings.Repeat("a", 100): strings.Repeat("a", 100),
	}
	for in, want := range ok {
		got, err := NormalizeRefineModel(in)
		if err != nil || got != want {
			t.Errorf("NormalizeRefineModel(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"-x", "--dangerously-skip-permissions", "opus 5", "a/b", strings.Repeat("a", 101)} {
		if got, err := NormalizeRefineModel(in); err == nil {
			t.Errorf("NormalizeRefineModel(%q) = %q, want error", in, got)
		}
	}
	_, err := NormalizeRefineModel(" -x ")
	if want := `invalid model "-x": use letters, digits and . _ : [ ] -, at most 100 characters, not starting with -`; err == nil || err.Error() != want {
		t.Errorf("error = %v, want %q", err, want)
	}
}
