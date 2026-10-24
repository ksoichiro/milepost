package store

import (
	"path/filepath"
	"testing"
)

// newTestStore opens a fresh store in a temporary directory and closes it
// when the test finishes.
func newTestStore(t *testing.T) *Store {
	t.Helper()
	s, err := Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
