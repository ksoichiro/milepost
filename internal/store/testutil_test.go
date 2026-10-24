package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/fuda/internal/rank"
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

// insertTask inserts a minimal task directly with SQL and returns its ID.
// It exists until CreateTask lands.
func insertTask(t *testing.T, s *Store, projectID, typeID, statusID string) string {
	t.Helper()
	ctx := t.Context()
	var number int64
	var lastRank sql.NullString
	err := s.DB().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(number), 0), MAX(rank) FROM tasks WHERE project_id = ?`, projectID,
	).Scan(&number, &lastRank)
	if err != nil {
		t.Fatalf("insertTask lookup: %v", err)
	}
	r := rank.Initial()
	if lastRank.Valid {
		if r, err = rank.Between(lastRank.String, ""); err != nil {
			t.Fatalf("insertTask rank: %v", err)
		}
	}
	id := ulid.Make().String()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = s.DB().ExecContext(ctx,
		`INSERT INTO tasks (id, project_id, number, title, type_id, status_id, rank, created_at, updated_at)
		 VALUES (?, ?, ?, 't', ?, ?, ?, ?, ?)`,
		id, projectID, number+1, typeID, statusID, r, now, now)
	if err != nil {
		t.Fatalf("insertTask: %v", err)
	}
	return id
}
