package store

import (
	"errors"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

// startAutoSession is what the scheduler and manager leave behind: the
// session, the branch record, the move to In Progress and the start comment.
func startAutoSession(t *testing.T, s *Store, id string) *model.AgentSession {
	t.Helper()
	a, err := s.CreateAgentSession(t.Context(), "milepost-auto-start", mustDisplayID(t, id), model.NewAgentSession{
		ConversationID: "c1", Trigger: model.AgentTriggerSchedule, Branch: "calm-fox", WorktreePath: "/tmp/wt"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordBranch(t.Context(), "milepost-auto-start", mustDisplayID(t, id), model.RecordBranchInput{Branch: "calm-fox", AgentID: a.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RecordAgentStart(t.Context(), "milepost-auto-start", mustDisplayID(t, id), "Auto-started agent session `"+a.ID+"` (default)."); err != nil {
		t.Fatal(err)
	}
	return a
}

func TestDiscardAutoStartUndoesTheStart(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Todo")})
	// An unrelated comment must stay.
	if _, err := s.AddComment(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.CreateCommentInput{Body: "keep me"}); err != nil {
		t.Fatal(err)
	}
	a := startAutoSession(t, s, "MOD-1")

	if err := s.DiscardAutoStart(t.Context(), "milepost-auto-start", a.ID); err != nil {
		t.Fatal(err)
	}
	d, err := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Todo" {
		t.Errorf("status = %q, want Todo", d.StatusName)
	}
	if len(d.Comments) != 1 || d.Comments[0].Body != "keep me" {
		t.Errorf("comments = %+v", d.Comments)
	}
	if len(d.Branches) != 0 || len(d.AgentSessions) != 0 {
		t.Errorf("branches = %+v, sessions = %+v", d.Branches, d.AgentSessions)
	}
	if _, err := s.GetAgentSession(t.Context(), a.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("session err = %v, want ErrNotFound", err)
	}
	// The task can be started again.
	b := startAutoSession(t, s, "MOD-1")
	if b.ID == a.ID {
		t.Error("same session id")
	}
}

func TestDiscardAutoStartKeepsAStatusSomebodyChanged(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x", Status: ptr("Todo")})
	a := startAutoSession(t, s, "MOD-1")
	if _, err := s.UpdateTask(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Status: ptr("Done")}); err != nil {
		t.Fatal(err)
	}
	if err := s.DiscardAutoStart(t.Context(), "milepost-auto-start", a.ID); err != nil {
		t.Fatal(err)
	}
	d, _ := s.GetTask(t.Context(), mustDisplayID(t, "MOD-1"))
	if d.StatusName != "Done" {
		t.Errorf("status = %q, want Done", d.StatusName)
	}
}

func TestDiscardAutoStartRefusesAManualSession(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	if err := s.DiscardAutoStart(t.Context(), "milepost-auto-start", a.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("err = %v, want ErrInvalid", err)
	}
	if err := s.DiscardAutoStart(t.Context(), "milepost-auto-start", "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}
