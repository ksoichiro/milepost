package refine

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func touch(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o755); err != nil { //nolint:gosec // test stub must be executable
		t.Fatal(err)
	}
}

func TestResolve(t *testing.T) {
	home := t.TempDir()
	configured := filepath.Join(t.TempDir(), "my-claude")
	touch(t, configured)
	local := filepath.Join(home, ".local", "bin", "claude")
	touch(t, local)

	onPath := func(string) (string, error) { return "/usr/bin/claude", nil }
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }

	got, err := Resolve(configured, onPath, home)
	if err != nil || got != configured {
		t.Errorf("configured: got %q, %v", got, err)
	}
	got, err = Resolve("", onPath, home)
	if err != nil || got != "/usr/bin/claude" {
		t.Errorf("PATH: got %q, %v", got, err)
	}
	got, err = Resolve("", notOnPath, home)
	if err != nil || got != local {
		t.Errorf("home: got %q, %v", got, err)
	}
}

// Not parallel: it swaps the package-level Homebrew directory.
func TestResolveHomebrewFallback(t *testing.T) {
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }
	brew := t.TempDir()
	old := homebrewBin
	homebrewBin = brew
	t.Cleanup(func() { homebrewBin = old })
	want := filepath.Join(brew, "claude")
	touch(t, want)

	got, err := Resolve("", notOnPath, t.TempDir())
	if err != nil || got != want {
		t.Errorf("homebrew: got %q, %v", got, err)
	}

	// ~/.local/bin wins over Homebrew.
	home := t.TempDir()
	local := filepath.Join(home, ".local", "bin", "claude")
	touch(t, local)
	got, err = Resolve("", notOnPath, home)
	if err != nil || got != local {
		t.Errorf("local before homebrew: got %q, %v", got, err)
	}
}

func TestResolveNothingFound(t *testing.T) {
	notOnPath := func(string) (string, error) { return "", errors.New("not found") }
	if _, err := os.Stat("/opt/homebrew/bin/claude"); err == nil {
		t.Skip("claude exists at the homebrew path")
	}
	_, err := Resolve("", notOnPath, t.TempDir())
	if err == nil {
		t.Fatal("expected error")
	}
	for _, want := range []string{"PATH", ".local/bin/claude", "/opt/homebrew/bin/claude"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not name %q", err, want)
		}
	}
}

func TestResolveConfiguredMissing(t *testing.T) {
	onPath := func(string) (string, error) { return "/usr/bin/claude", nil }
	_, err := Resolve(filepath.Join(t.TempDir(), "nope"), onPath, t.TempDir())
	if err == nil {
		t.Fatal("a missing configured path must not fall back silently")
	}
}
