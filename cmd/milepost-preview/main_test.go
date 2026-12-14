package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPreviewBinaryMissing(t *testing.T) {
	t.Parallel()
	wt := t.TempDir()
	_, err := previewBinary(wt)
	if err == nil {
		t.Fatal("want an error when bin/milepost is missing")
	}
	want := filepath.Join(wt, "bin", "milepost") + " not found, run 'make build' first"
	if err.Error() != want {
		t.Errorf("error = %q, want %q", err, want)
	}
}

func TestPreviewBinaryFound(t *testing.T) {
	t.Parallel()
	wt := t.TempDir()
	bin := filepath.Join(wt, "bin", "milepost")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	got, err := previewBinary(wt)
	if err != nil {
		t.Fatal(err)
	}
	if got != bin {
		t.Errorf("binary = %q, want %q", got, bin)
	}
}

// A worktree that still has only the old bin/fuda (from before the rename)
// must not pass the check: make build no longer creates or updates it.
func TestPreviewBinaryIgnoresOldName(t *testing.T) {
	t.Parallel()
	wt := t.TempDir()
	if err := os.MkdirAll(filepath.Join(wt, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(wt, "bin", "fuda"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := previewBinary(wt); err == nil || !strings.Contains(err.Error(), "bin/milepost") {
		t.Errorf("err = %v, want bin/milepost not found", err)
	}
}
