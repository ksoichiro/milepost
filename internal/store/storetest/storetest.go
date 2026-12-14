// Package storetest speeds up tests that need a migrated database. Applying
// every migration costs far more under -race than copying a finished file, so
// a package's TestMain builds one template and each test copies it.
package storetest

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/ksoichiro/milepost/internal/store"
)

// templatePath is the migrated, closed database file. It is empty when Main
// has not run, in which case Open falls back to a plain store.Open.
var templatePath string

// Main builds the template database, runs run (normally m.Run) and removes the
// template. Call it from TestMain: os.Exit(storetest.Main(m.Run)).
func Main(run func() int) int {
	dir, err := os.MkdirTemp("", "milepost-storetest-")
	if err != nil {
		fmt.Fprintln(os.Stderr, "storetest:", err)
		return 1
	}
	defer func() { _ = os.RemoveAll(dir) }()
	path := filepath.Join(dir, "template.db")
	s, err := store.Open(context.Background(), path)
	if err != nil {
		fmt.Fprintln(os.Stderr, "storetest:", err)
		return 1
	}
	// Closing checkpoints the WAL, so the main file holds everything and the
	// copy needs no -wal or -shm companion.
	if err := s.Close(); err != nil {
		fmt.Fprintln(os.Stderr, "storetest:", err)
		return 1
	}
	templatePath = path
	return run()
}

// Open has the signature of store.Open. It seeds path with a copy of the
// template first, so the migrations are already applied and Open only checks
// them. Use store.Open directly in tests of the migrations themselves.
func Open(ctx context.Context, path string) (*store.Store, error) {
	if templatePath != "" {
		if err := copyTemplate(path); err != nil {
			return nil, err
		}
	}
	return store.Open(ctx, path)
}

func copyTemplate(dst string) error {
	b, err := os.ReadFile(templatePath)
	if err != nil {
		return fmt.Errorf("read template database: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	return os.WriteFile(dst, b, 0o644)
}
