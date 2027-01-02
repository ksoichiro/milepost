package cli

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestNewLookPath(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "codex")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
	notFound := func(string) (string, error) { return "", errors.New("not found") }
	calls := 0
	login := func() ([]string, error) { calls++; return []string{"PATH=" + dir}, nil }

	lp := newLookPath(notFound, login)
	if got, err := lp("codex"); err != nil || got != bin {
		t.Errorf("login PATH: got %q, %v", got, err)
	}
	if _, err := lp("missing"); err == nil {
		t.Error("missing binary: want error")
	}
	if calls != 1 {
		t.Errorf("login env read %d times, want 1", calls)
	}

	own := func(string) (string, error) { return "/usr/bin/codex", nil }
	if got, _ := newLookPath(own, login)("codex"); got != "/usr/bin/codex" {
		t.Errorf("own PATH first: got %q", got)
	}

	failing := func() ([]string, error) { return nil, errors.New("no shell") }
	if _, err := newLookPath(notFound, failing)("codex"); err == nil {
		t.Error("login env failure: want original error")
	}
}

func TestLoginShell(t *testing.T) {
	t.Setenv("SHELL", "/opt/fish")
	if got := loginShell(); got != "/opt/fish" {
		t.Errorf("SHELL is set: got %q", got)
	}
	t.Setenv("SHELL", "")
	if got := loginShell(); got == "" {
		t.Error("SHELL is empty: no shell")
	}

	only := func(shells ...string) func(string) bool {
		return func(s string) bool { return slices.Contains(shells, s) }
	}
	for _, tc := range []struct {
		goos   string
		exists func(string) bool
		want   string
	}{
		{"darwin", only("/bin/zsh", "/bin/bash"), "/bin/zsh"},
		{"linux", only("/bin/zsh", "/bin/bash"), "/bin/bash"},
		{"linux", only(), "/bin/sh"},
	} {
		if got := defaultShell(tc.goos, tc.exists); got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.goos, got, tc.want)
		}
	}
}
