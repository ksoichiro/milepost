package store

import (
	"path/filepath"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

// TestMigrationAddsWaitingStatus seeds statuses as they were before the
// waiting category existed and checks that opening the store adds a Waiting
// status in front of the finished ones, without touching a project that
// already uses the name.
func TestMigrationAddsWaitingStatus(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fuda.db")
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), 8); err != nil {
		t.Fatal(err)
	}
	const now = "2026-10-31T00:00:00.000000000Z"
	projects := []struct{ id, prefix string }{{"p1", "MOD"}, {"p2", "OWN"}}
	statuses := []struct{ id, project, name, cat, rank string }{
		{"s1", "p1", "Backlog", "backlog", "a0"},
		{"s2", "p1", "In Progress", "in_progress", "a1"},
		// A status the owner added between In Progress and Done.
		{"s3", "p1", "Review", "in_progress", "a1V"},
		{"s4", "p1", "Done", "done", "a2"},
		{"s5", "p1", "Canceled", "canceled", "a3"},
		{"s6", "p2", "Waiting", "in_progress", "a0"},
		{"s7", "p2", "Done", "done", "a1"},
		{"s8", "p2", "Canceled", "canceled", "a2"},
	}
	for _, p := range projects {
		if _, err := db.ExecContext(t.Context(),
			`INSERT INTO projects (id, prefix, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`,
			p.id, p.prefix, p.prefix, now, now); err != nil {
			t.Fatal(err)
		}
	}
	for _, st := range statuses {
		if _, err := db.ExecContext(t.Context(),
			`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
			st.id, st.project, st.name, st.cat, st.rank, now, now); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	got, err := s.ListStatuses(t.Context(), "MOD")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Backlog", "In Progress", "Review", "Waiting", "Done", "Canceled"}
	if len(got) != len(want) {
		t.Fatalf("MOD statuses = %+v, want %v", got, want)
	}
	for i, st := range got {
		if st.Name != want[i] {
			t.Errorf("MOD status[%d] = %q, want %q", i, st.Name, want[i])
		}
		if st.Name == "Waiting" && (st.Category != model.CategoryWaiting || st.IsDefault) {
			t.Errorf("Waiting = %+v", st)
		}
	}

	own, err := s.ListStatuses(t.Context(), "OWN")
	if err != nil {
		t.Fatal(err)
	}
	if len(own) != 3 || own[0].Name != "Waiting" || own[0].Category != model.CategoryInProgress {
		t.Errorf("OWN statuses = %+v, want the owner's Waiting kept as in_progress", own)
	}
}

// TestMigrationsApplyToFreshDatabase is the check make deploy runs before it
// touches the running server. Two migrations that share a version only show
// up once both branches are merged, so no branch's own CI catches them, and
// goose then refuses to start the server. Keep this test fast and
// self-contained: it runs on every deploy.
func TestMigrationsApplyToFreshDatabase(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fuda.db")
	s, err := Open(t.Context(), path)
	if err != nil {
		t.Fatalf("open a fresh database: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	provider, err := newMigrationProvider(s.DB())
	if err != nil {
		t.Fatal(err)
	}
	pending, err := provider.HasPending(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if pending {
		t.Error("migrations are still pending after Open")
	}
}
