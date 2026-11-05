package store

import (
	"path/filepath"
	"testing"
	"time"
)

func TestOpenCreatesSchema(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	names := []string{
		"projects", "task_types", "statuses", "milestones", "tasks",
		"comments", "relations", "activity", "events", "tasks_fts",
	}
	for _, name := range names {
		var got string
		err := s.DB().QueryRowContext(t.Context(),
			`SELECT name FROM sqlite_master WHERE name = ?`, name).Scan(&got)
		if err != nil {
			t.Errorf("table %s missing: %v", name, err)
		}
	}
}

func TestOpenPragmas(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	var mode string
	if err := s.DB().QueryRowContext(t.Context(), `PRAGMA journal_mode`).Scan(&mode); err != nil {
		t.Fatal(err)
	}
	if mode != "wal" {
		t.Errorf("journal_mode = %q, want wal", mode)
	}
	var fk int
	if err := s.DB().QueryRowContext(t.Context(), `PRAGMA foreign_keys`).Scan(&fk); err != nil {
		t.Fatal(err)
	}
	if fk != 1 {
		t.Errorf("foreign_keys = %d, want 1", fk)
	}
}

func TestOpenIsIdempotent(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "sub", "fuda.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(t.Context(), path)
	if err != nil {
		t.Fatalf("second Open: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestTimestampStringsSortChronologically(t *testing.T) {
	t.Parallel()
	// Nanoseconds ending in zeros are trimmed by RFC3339Nano, which would make
	// the earlier string sort after the later one ("Z" sorts after digits).
	base := time.Date(2026, 1, 2, 3, 4, 5, 500_000_000, time.UTC)
	later := base.Add(10 * time.Microsecond)
	a, b := formatTime(base), formatTime(later)
	if a >= b {
		t.Errorf("formatTime(%v) = %q should sort before formatTime(%v) = %q", base, a, later, b)
	}
}
