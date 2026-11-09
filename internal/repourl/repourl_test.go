package repourl

import (
	"context"
	"os/exec"
	"testing"
)

func TestNormalize(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"git@github.com:ksoichiro/fuda.git":            "https://github.com/ksoichiro/fuda",
		"git@github.com:ksoichiro/fuda":                "https://github.com/ksoichiro/fuda",
		"https://github.com/ksoichiro/fuda.git":        "https://github.com/ksoichiro/fuda",
		"https://github.com/ksoichiro/fuda":            "https://github.com/ksoichiro/fuda",
		"https://github.com/ksoichiro/fuda/":           "https://github.com/ksoichiro/fuda",
		"ssh://git@github.com/ksoichiro/fuda.git":      "https://github.com/ksoichiro/fuda",
		"https://user:token@github.com/ksoichiro/fuda": "https://github.com/ksoichiro/fuda",
		"  https://github.com/ksoichiro/fuda.git\n":    "https://github.com/ksoichiro/fuda",
		"git@gitlab.com:o/r.git":                       "",
		"https://github.example.com/o/r.git":           "",
		"https://github.com/onlyowner":                 "",
		"https://github.com/o/r/extra":                 "",
		"/Users/me/src/repo":                           "",
		"":                                             "",
	}
	for in, want := range cases {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOrigin(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	// A separate directory: results are cached per path.
	if got := Origin(context.Background(), t.TempDir()); got != "" {
		t.Errorf("non-repo = %q", got)
	}
	if got := Origin(context.Background(), ""); got != "" {
		t.Errorf("empty path = %q", got)
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"remote", "add", "origin", "git@github.com:o/r.git"},
	} {
		cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if got := Origin(context.Background(), dir); got != "https://github.com/o/r" {
		t.Errorf("origin = %q", got)
	}
}
