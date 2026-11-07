package cli

import (
	"errors"
	"os"
	"path/filepath"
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
