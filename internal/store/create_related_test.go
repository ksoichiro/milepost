package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

func TestCreateTaskRelatedTo(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	got, err := s.CreateTask(t.Context(), "me", "AAA", model.CreateTaskInput{
		Title: "derived", RelatedTo: []string{"AAA-1", "AAA-2", "AAA-1"}})
	if err != nil {
		t.Fatal(err)
	}
	rel, err := s.ListRelated(t.Context(), mustDisplayID(t, got.DisplayID))
	if err != nil || len(rel) != 2 || rel[0].DisplayID != "AAA-1" || rel[1].DisplayID != "AAA-2" {
		t.Fatalf("related = %+v, %v", rel, err)
	}
	for _, id := range []string{got.DisplayID, "AAA-1", "AAA-2"} {
		var n int
		if err := s.DB().QueryRow(`SELECT COUNT(*) FROM activity a JOIN tasks t ON t.id = a.task_id
			JOIN projects p ON p.id = t.project_id WHERE p.prefix || '-' || t.number = ? AND a.field = 'relation'`, id).Scan(&n); err != nil {
			t.Fatal(err)
		}
		want := 1
		if id == got.DisplayID {
			want = 2
		}
		if n != want {
			t.Errorf("%s relation activity rows = %d, want %d", id, n, want)
		}
	}
	if n := countEvents(t, s, "relation.added"); n != 2 {
		t.Errorf("relation.added events = %d, want 2", n)
	}
}

func TestCreateTaskRelatedToRejectedCreatesNothing(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	for _, bad := range []string{"AAA-99", "BBB-1", "nope"} {
		_, err := s.CreateTask(t.Context(), "me", "AAA", model.CreateTaskInput{Title: "x", RelatedTo: []string{"AAA-1", bad}})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("related_to %q: err = %v, want ErrInvalid", bad, err)
		}
	}
	if _, err := s.GetTask(t.Context(), mustDisplayID(t, "AAA-3")); !errors.Is(err, ErrNotFound) {
		t.Errorf("AAA-3 exists after rejected creates: %v", err)
	}
	if n := countEvents(t, s, "relation.added"); n != 0 {
		t.Errorf("relation.added events = %d, want 0", n)
	}
}

func TestCreateTaskLinksAgentSessionTask(t *testing.T) {
	t.Parallel()
	s := relSetup(t)
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "AAA-1"), model.NewAgentSession{ClaudeSessionID: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	related := func(in model.CreateTaskInput) []model.RelatedTask {
		t.Helper()
		got, err := s.CreateTask(t.Context(), "me", "AAA", in)
		if err != nil {
			t.Fatal(err)
		}
		rel, err := s.ListRelated(t.Context(), mustDisplayID(t, got.DisplayID))
		if err != nil {
			t.Fatal(err)
		}
		return rel
	}
	if rel := related(model.CreateTaskInput{Title: "d1", AgentID: a.ID}); len(rel) != 1 || rel[0].DisplayID != "AAA-1" {
		t.Errorf("session default: related = %+v", rel)
	}
	// An explicit related_to wins over the session.
	if rel := related(model.CreateTaskInput{Title: "d2", AgentID: a.ID, RelatedTo: []string{"AAA-2"}}); len(rel) != 1 || rel[0].DisplayID != "AAA-2" {
		t.Errorf("explicit: related = %+v", rel)
	}
	// An unknown session is ignored, not an error.
	if rel := related(model.CreateTaskInput{Title: "d3", AgentID: "no-such-session"}); len(rel) != 0 {
		t.Errorf("unknown session: related = %+v", rel)
	}
	// A session on a task of another project is ignored.
	b, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "BBB-1"), model.NewAgentSession{ClaudeSessionID: "c2"})
	if err != nil {
		t.Fatal(err)
	}
	if rel := related(model.CreateTaskInput{Title: "d4", AgentID: b.ID}); len(rel) != 0 {
		t.Errorf("foreign-project session: related = %+v", rel)
	}
}
