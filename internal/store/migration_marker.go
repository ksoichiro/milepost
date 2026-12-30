package store

import (
	"errors"
	"log/slog"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// migrationMarker is a file next to the database at path that holds the process
// ID of the server while it applies migrations. The server does not listen yet
// then, so an update that waits for it cannot ask over HTTP whether it is busy or
// broken.
func migrationMarker(path string) string { return path + ".migrating" }

// markMigration only logs a failure: the marker is for the ones who wait, and
// the migration works without it.
func markMigration(path string) {
	if err := os.WriteFile(migrationMarker(path), []byte(strconv.Itoa(os.Getpid())), 0o600); err != nil {
		slog.Warn("mark the running migration", "err", err)
	}
}

// MigrationPID returns the ID of the process that is applying migrations to the
// database at path, or 0 when there is none. It does not open the database.
func MigrationPID(path string) int {
	b, err := os.ReadFile(migrationMarker(path))
	if err != nil {
		return 0
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 0 {
		return 0
	}
	// EPERM: it exists and belongs to another user.
	if err := syscall.Kill(pid, 0); err != nil && !errors.Is(err, syscall.EPERM) {
		return 0
	}
	return pid
}
