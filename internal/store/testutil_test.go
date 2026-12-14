package store

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// templatePath is a migrated, closed database that newTestStore copies.
// Applying every migration costs far more under -race than copying a file.
var templatePath string

func TestMain(m *testing.M) {
	os.Exit(runWithTemplate(m))
}

func runWithTemplate(m *testing.M) int {
	dir, err := os.MkdirTemp("", "milepost-store-template-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "template.db")
	s, err := Open(context.Background(), path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Closing checkpoints the WAL, so the copy needs no -wal or -shm file.
	if err := s.Close(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	templatePath = path
	return m.Run()
}

// newTestStore opens a store over a copy of the migrated template in a
// temporary directory and closes it when the test finishes. Tests of the
// migrations and of Open itself call Open on an empty path instead.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), "fuda.db")
	b, err := os.ReadFile(templatePath)
	if err != nil {
		t.Fatalf("read template: %v", err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatalf("copy template: %v", err)
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
