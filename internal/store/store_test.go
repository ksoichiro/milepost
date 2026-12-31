package store

import (
	"context"
	"database/sql"
	"errors"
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

// A canceled context makes database/sql roll back on its own goroutine, and
// Tx.Rollback then returns before that is done. The next writer must not start
// until the transaction has let go of SQLite's write lock.
func TestWithTxWaitsForTheRollbackOfACanceledContext(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	// A scan into RawBytes keeps the rows, and with them the rollback, waiting
	// until the rows are closed.
	var rows *sql.Rows
	held := make(chan struct{})
	canceled := make(chan error, 1)
	go func() {
		canceled <- s.withTx(ctx, func(tx *sql.Tx) error {
			if _, err := tx.Exec(`DELETE FROM runner_jobs`); err != nil {
				return err
			}
			var err error
			if rows, err = tx.Query(`SELECT name FROM sqlite_master`); err != nil {
				return err
			}
			rows.Next()
			var raw sql.RawBytes
			if err := rows.Scan(&raw); err != nil {
				return err
			}
			cancel()
			// ErrTxDone says that the other goroutine has the rollback.
			for !errors.Is(tx.Commit(), sql.ErrTxDone) {
				time.Sleep(time.Millisecond)
			}
			close(held)
			return ctx.Err()
		})
	}()
	select {
	case <-held:
	case err := <-canceled:
		t.Fatalf("withTx = %v before the rollback was held", err)
	}

	select {
	case err := <-canceled:
		t.Errorf("withTx returned (%v) before the rollback was done", err)
		if err := s.SweepRunnerJobs(t.Context()); err != nil {
			t.Errorf("next writer: %v", err)
		}
		_ = rows.Close()
		return
	case <-time.After(200 * time.Millisecond):
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatalf("withTx = %v, want context.Canceled", err)
	}
	if err := s.SweepRunnerJobs(t.Context()); err != nil {
		t.Fatalf("next writer: %v", err)
	}
}

// otherProcess opens the database of s a second time and takes the write lock,
// as Litestream does. The returned function gives the lock back.
func otherProcess(t *testing.T, s *Store) (release func()) {
	t.Helper()
	var path string
	if err := s.db.QueryRowContext(t.Context(), `SELECT file FROM pragma_database_list WHERE name = 'main'`).Scan(&path); err != nil {
		t.Fatal(err)
	}
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	conn, err := db.Conn(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	if _, err := conn.ExecContext(t.Context(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	return func() {
		if _, err := conn.ExecContext(t.Context(), `ROLLBACK`); err != nil {
			t.Error(err)
		}
	}
}

func TestWithTxWaitsForAWriteLockOfAnotherProcess(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	release := otherProcess(t, s)
	done := make(chan error, 1)
	go func() {
		done <- s.withTx(t.Context(), func(tx *sql.Tx) error {
			var n int
			if err := tx.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n); err != nil {
				return err
			}
			_, err := tx.Exec(`DELETE FROM settings WHERE key = 'none'`)
			return err
		})
	}()
	select {
	case err := <-done:
		t.Errorf("withTx did not wait for the lock: %v", err)
		release()
	case <-time.After(200 * time.Millisecond):
		release()
		if err := <-done; err != nil {
			t.Errorf("withTx after the lock was released: %v", err)
		}
	}
}

func TestReadTxDoesNotWaitForAWriteLock(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	defer otherProcess(t, s)()
	start := time.Now()
	if err := s.readTx(t.Context(), func(tx *sql.Tx) error {
		var n int
		return tx.QueryRow(`SELECT COUNT(*) FROM settings`).Scan(&n)
	}); err != nil {
		t.Fatal(err)
	}
	// busy_timeout is 5 seconds: a read that waits fails after that.
	if d := time.Since(start); d > 4*time.Second {
		t.Errorf("readTx took %s", d)
	}
}
