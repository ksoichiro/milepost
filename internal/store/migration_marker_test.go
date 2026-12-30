package store

import (
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"
)

func TestOpenMarksARunningMigration(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "milepost.db")
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 8); err != nil {
		t.Fatal(err)
	}
	// A write lock keeps the migration of Open waiting (busy_timeout).
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	if _, err := conn.ExecContext(t.Context(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	opened := make(chan error, 1)
	go func() {
		s, err := Open(t.Context(), path)
		if err == nil {
			err = s.Close()
		}
		opened <- err
	}()
	seen := 0
	for deadline := time.Now().Add(4 * time.Second); seen == 0 && time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		seen = MigrationPID(path)
	}
	if _, err := conn.ExecContext(t.Context(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if err := <-opened; err != nil {
		t.Fatal(err)
	}
	if seen != os.Getpid() {
		t.Errorf("MigrationPID during the migration = %d, want %d", seen, os.Getpid())
	}
	if got := MigrationPID(path); got != 0 {
		t.Errorf("MigrationPID after the migration = %d, want 0", got)
	}
}

func TestMigrationPIDIgnoresAStaleMarker(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "milepost.db")
	// Above the highest PID of Linux and macOS, so no process has it.
	for _, content := range []string{strconv.Itoa(1 << 30), "", "x", "-1", "0"} {
		if err := os.WriteFile(migrationMarker(path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := MigrationPID(path); got != 0 {
			t.Errorf("MigrationPID with marker %q = %d, want 0", content, got)
		}
	}
}

// The process ID in a marker that a killed server left may belong to another
// process by now, so the next start removes it even with nothing to migrate.
func TestOpenRemovesALeftMarker(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "milepost.db")
	for range 2 {
		s, err := Open(t.Context(), path)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if got := MigrationPID(path); got != 0 {
			t.Fatalf("MigrationPID = %d, want 0", got)
		}
		if err := os.WriteFile(migrationMarker(path), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if got := MigrationPID(path); got != 0 {
		t.Errorf("MigrationPID = %d, want 0", got)
	}
}
