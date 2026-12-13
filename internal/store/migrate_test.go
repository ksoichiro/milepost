package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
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

// conversationIDMigration is the version of 00029_agent_conversation_id.sql.
// Renumber it together with the file when main takes the number first.
const conversationIDMigration = 29

// TestMigrationRenamesConversationID checks that the rename keeps the
// conversation ID of sessions that exist before it, and that down restores
// the old column.
func TestMigrationRenamesConversationID(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "fuda.db")
	db, err := openDB(t.Context(), path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), conversationIDMigration-1); err != nil {
		t.Fatal(err)
	}
	const now = "2026-11-07T00:00:00.000000000Z"
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(t.Context(), q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO projects (id, prefix, name, created_at, updated_at) VALUES ('p1', 'MOD', 'MOD', ?, ?)`, now, now)
	exec(`INSERT INTO agent_sessions (id, project_id, kind, title, claude_session_id, state, actor, created_at, updated_at)
		VALUES ('s1', 'p1', 'chat', '', 'conv-1', 'idle', 'owner', ?, ?)`, now, now)

	if _, err := provider.UpTo(t.Context(), conversationIDMigration); err != nil {
		t.Fatal(err)
	}
	var got string
	if err := db.QueryRowContext(t.Context(), `SELECT conversation_id FROM agent_sessions WHERE id = 's1'`).Scan(&got); err != nil || got != "conv-1" {
		t.Errorf("conversation_id after up = %q, %v, want conv-1", got, err)
	}
	if _, err := provider.DownTo(t.Context(), conversationIDMigration-1); err != nil {
		t.Fatal(err)
	}
	if err := db.QueryRowContext(t.Context(), `SELECT claude_session_id FROM agent_sessions WHERE id = 's1'`).Scan(&got); err != nil || got != "conv-1" {
		t.Errorf("claude_session_id after down = %q, %v, want conv-1", got, err)
	}
}

// A Prompt the owner changed moves to the server-wide Launch template, and the
// old built-in one is dropped so the new built-in text applies.
func TestMigrationMovesAutoStartPromptToLaunchTemplate(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct {
		name, prompt, want string
	}{
		{"changed", "{id} please", "{id} please"},
		{"old default", "{id} をやって", ""},
		{"blank", "  ", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			db, err := openDB(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = db.Close() })
			provider, err := newMigrationProvider(db)
			if err != nil {
				t.Fatal(err)
			}
			const version = 41
			if _, err := provider.UpTo(t.Context(), version-1); err != nil {
				t.Fatal(err)
			}
			raw, _ := json.Marshal(map[string]any{"enabled": true, "max_working": 2, "prompt": tt.prompt})
			if _, err := db.ExecContext(t.Context(),
				`INSERT INTO settings (key, value, updated_by, updated_at) VALUES ('agent_auto_start', ?, 'owner', 'now')`, string(raw)); err != nil {
				t.Fatal(err)
			}
			if _, err := provider.UpTo(t.Context(), version); err != nil {
				t.Fatal(err)
			}
			var got string
			err = db.QueryRowContext(t.Context(), `SELECT value FROM settings WHERE key = 'agent_launch_template'`).Scan(&got)
			if tt.want == "" {
				if !errors.Is(err, sql.ErrNoRows) {
					t.Fatalf("launch template = %q, %v, want none", got, err)
				}
			} else if err != nil || got != tt.want {
				t.Fatalf("launch template = %q, %v, want %q", got, err, tt.want)
			}
			var kept string
			if err := db.QueryRowContext(t.Context(), `SELECT value FROM settings WHERE key = 'agent_auto_start'`).Scan(&kept); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(kept, "prompt") || !strings.Contains(kept, `"max_working":2`) {
				t.Errorf("agent_auto_start = %s, want the prompt removed and the rest kept", kept)
			}
		})
	}
}

// The projects chosen in the server-wide setting become the projects with
// agent_auto_start on, and the setting loses project_ids.
func TestMigrationMovesAutoStartProjectIDsToProjects(t *testing.T) {
	t.Parallel()
	db, err := openDB(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	provider, err := newMigrationProvider(db)
	if err != nil {
		t.Fatal(err)
	}
	const version = 48
	if _, err := provider.UpTo(t.Context(), version-1); err != nil {
		t.Fatal(err)
	}
	const now = "2026-11-12T00:00:00.000000000Z"
	for _, id := range []string{"p1", "p2", "p3"} {
		if _, err := db.ExecContext(t.Context(),
			`INSERT INTO projects (id, prefix, name, created_at, updated_at) VALUES (?, ?, ?, ?, ?)`, id, strings.ToUpper(id), id, now, now); err != nil {
			t.Fatal(err)
		}
	}
	raw, _ := json.Marshal(map[string]any{"enabled": true, "max_working": 2, "project_ids": []string{"p1", "p3", "gone"}})
	if _, err := db.ExecContext(t.Context(),
		`INSERT INTO settings (key, value, updated_by, updated_at) VALUES ('agent_auto_start', ?, 'owner', 'now')`, string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(t.Context(), version); err != nil {
		t.Fatal(err)
	}
	rows, err := db.QueryContext(t.Context(), `SELECT id FROM projects WHERE agent_auto_start = 1 ORDER BY id`)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			t.Fatal(err)
		}
		got = append(got, id)
	}
	if fmt.Sprint(got) != "[p1 p3]" {
		t.Errorf("projects with agent_auto_start = %v, want [p1 p3]", got)
	}
	var kept string
	if err := db.QueryRowContext(t.Context(), `SELECT value FROM settings WHERE key = 'agent_auto_start'`).Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(kept, "project_ids") || !strings.Contains(kept, `"max_working":2`) {
		t.Errorf("agent_auto_start = %s, want project_ids removed and the rest kept", kept)
	}
}
