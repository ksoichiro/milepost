package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestAddCommentRecordsActorAndActivity(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	c, err := s.AddComment(t.Context(), "agent-1", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "  progress\n"})
	if err != nil {
		t.Fatal(err)
	}
	if c.Actor != "agent-1" || c.Body != "  progress\n" || c.TaskID != task.ID {
		t.Errorf("comment = %+v", c)
	}
	acts := activityRows(t, s, "MOD-1")
	last := acts[len(acts)-1]
	if last.Field != "comment" || last.Actor != "agent-1" || strVal(last.NewValue) != c.ID || last.OldValue != nil {
		t.Errorf("activity = %+v", last)
	}
	var payload string
	if err := s.DB().QueryRow(`SELECT payload FROM events WHERE type = 'comment.added' AND task_id = ?`, task.ID).Scan(&payload); err != nil {
		t.Fatal(err)
	}
	want := `{"comment_id":"` + c.ID + `","display_id":"MOD-1"}`
	if payload != want {
		t.Errorf("payload = %s, want %s", payload, want)
	}
	list, err := s.ListComments(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil || len(list) != 1 || list[0].ID != c.ID {
		t.Errorf("ListComments = %+v, %v", list, err)
	}
}

func TestAddCommentEmptyBodyRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	for _, body := range []string{"", " \n\t"} {
		_, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: body})
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("body %q err = %v, want ErrInvalid", body, err)
		}
	}
	if _, err := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-9"), model.CreateCommentInput{Body: "x"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing task err = %v, want ErrNotFound", err)
	}
}

func TestUpdateCommentSilent(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	c, _ := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "old"})
	before := len(activityRows(t, s, "MOD-1"))
	u, err := s.UpdateComment(t.Context(), "a", c.ID, "new")
	if err != nil || u.Body != "new" || u.Actor != "a" {
		t.Fatalf("UpdateComment = %+v, %v", u, err)
	}
	if got := len(activityRows(t, s, "MOD-1")); got != before {
		t.Errorf("activity rows %d -> %d, want unchanged", before, got)
	}
	if _, err := s.UpdateComment(t.Context(), "a", c.ID, " "); !errors.Is(err, ErrInvalid) {
		t.Errorf("empty err = %v", err)
	}
	if _, err := s.UpdateComment(t.Context(), "b", "nope", "x"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing err = %v", err)
	}
}

func TestDeleteCommentRemovesRow(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	c, _ := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "hi"})
	if err := s.DeleteComment(t.Context(), "a", c.ID); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListComments(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil || len(list) != 0 {
		t.Errorf("ListComments = %+v, %v; want empty", list, err)
	}
	if err := s.DeleteComment(t.Context(), "a", c.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("second delete err = %v, want ErrNotFound", err)
	}
}

func TestEditCommentByOtherActorForbidden(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	c, _ := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "old"})
	if _, err := s.UpdateComment(t.Context(), "b", c.ID, "new"); !errors.Is(err, ErrForbidden) {
		t.Errorf("update err = %v, want ErrForbidden", err)
	}
	if err := s.DeleteComment(t.Context(), "b", c.ID); !errors.Is(err, ErrForbidden) {
		t.Errorf("delete err = %v, want ErrForbidden", err)
	}
	list, _ := s.ListComments(t.Context(), mustDisplayID(t, "MOD-1"))
	if len(list) != 1 || list[0].Body != "old" {
		t.Errorf("comments = %+v, want the original untouched", list)
	}
}

func TestEditRefineResultCommentRejected(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	c, _ := s.AddComment(t.Context(), "a", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "proposal"})
	now := nowString()
	if _, err := s.DB().Exec(
		`INSERT INTO refinements (id, task_id, state, actor, base_title, comment_id, started_at, created_at, updated_at)
		 SELECT 'r1', id, 'succeeded', 'a', title, ?, ?, ?, ? FROM tasks`, c.ID, now, now, now); err != nil {
		t.Fatal(err)
	}
	if _, err := s.UpdateComment(t.Context(), "a", c.ID, "new"); !errors.Is(err, ErrInvalid) {
		t.Errorf("update err = %v, want ErrInvalid", err)
	}
	if err := s.DeleteComment(t.Context(), "a", c.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("delete err = %v, want ErrInvalid", err)
	}
}
