package store

import (
	"errors"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

const (
	startWorkRefusal = "A chat about a task cannot start work on it"
	pendingRefusal   = "A Refine proposal is pending for this task"
)

type chatRulesEnv struct {
	s      *Store
	about  *model.AgentSession // chat about MOD-1
	plain  *model.AgentSession
	task   *model.AgentSession // task session on MOD-2
	taskID string              // MOD-1 row id
}

func newChatRulesEnv(t *testing.T) *chatRulesEnv {
	t.Helper()
	s := newTestStore(t)
	mustRepoProject(t, s, "MOD")
	t1 := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "one", Body: ptr("body")})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "two"})
	about := newTaskChat(t, s, "MOD", "MOD-1")
	plain := newChat(t, s, "MOD", "plain")
	ts, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-2"), model.NewAgentSession{
		ConversationID: "55555555-5555-5555-5555-555555555555"})
	if err != nil {
		t.Fatal(err)
	}
	return &chatRulesEnv{s: s, about: about, plain: plain, task: ts, taskID: t1.ID}
}

func TestChatCannotStartSubjectTask(t *testing.T) {
	t.Parallel()
	e := newChatRulesEnv(t)
	inProgress := model.UpdateTaskInput{Status: ptr("In Progress")}
	_, err := e.s.UpdateTask(WithAgentSession(t.Context(), e.about.ID), "agent", mustDisplayID(t, "MOD-1"), inProgress)
	if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), startWorkRefusal) {
		t.Fatalf("chat on its subject = %v, want ErrInvalid %q", err, startWorkRefusal)
	}
	cases := []struct {
		name string
		sid  string
		id   string
	}{
		{"other task", e.about.ID, "MOD-2"},
		{"plain chat", e.plain.ID, "MOD-1"},
		{"task session", e.task.ID, "MOD-1"},
		{"no session", "", "MOD-1"},
		{"unknown id", "nope", "MOD-1"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := e.s.UpdateTask(WithAgentSession(t.Context(), c.sid), "agent", mustDisplayID(t, c.id), inProgress); err != nil {
				t.Errorf("UpdateTask = %v, want success", err)
			}
		})
	}
}

func TestChatMayChangeOtherStatus(t *testing.T) {
	t.Parallel()
	e := newChatRulesEnv(t)
	ctx := WithAgentSession(t.Context(), e.about.ID)
	for _, st := range []string{"Waiting", "Done"} {
		if _, err := e.s.UpdateTask(ctx, "agent", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Status: ptr(st)}); err != nil {
			t.Errorf("move to %s = %v", st, err)
		}
	}
}

func TestChatBodyRuleByRefineState(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		setup   string // SQL run against the refinements of the task; empty for none
		blocked bool
	}{
		{"none", "", false},
		{"running", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
			SELECT 'r1', id, 'running', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z' FROM tasks WHERE number = 1`, true},
		{"succeeded unapplied", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
			SELECT 'r1', id, 'succeeded', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z' FROM tasks WHERE number = 1`, true},
		{"succeeded dismissed", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at, dismissed_at)
			SELECT 'r1', id, 'succeeded', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z' FROM tasks WHERE number = 1`, false},
		{"succeeded applied", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at, applied_at)
			SELECT 'r1', id, 'succeeded', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z' FROM tasks WHERE number = 1`, false},
		{"succeeded auto-applied unreviewed", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at, applied_at, auto_applied)
			SELECT 'r1', id, 'succeeded', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-02T00:00:00Z', 1 FROM tasks WHERE number = 1`, false},
		{"failed", `INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
			SELECT 'r1', id, 'failed', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z' FROM tasks WHERE number = 1`, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := newChatRulesEnv(t)
			if c.setup != "" {
				if _, err := e.s.DB().Exec(c.setup); err != nil {
					t.Fatal(err)
				}
			}
			ctx := WithAgentSession(t.Context(), e.about.ID)
			id := mustDisplayID(t, "MOD-1")
			edits := map[string]model.UpdateTaskInput{
				"body":       {Body: ptr("new body")},
				"title":      {Title: ptr("new title")},
				"clear_body": {ClearBody: true},
			}
			for name, in := range edits {
				_, err := e.s.UpdateTask(ctx, "agent", id, in)
				if c.blocked {
					if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), pendingRefusal) {
						t.Errorf("%s = %v, want ErrConflict %q", name, err, pendingRefusal)
					}
				} else if err != nil {
					t.Errorf("%s = %v, want success", name, err)
				}
			}
			if _, err := e.s.UpdateTask(ctx, "agent", id, model.UpdateTaskInput{Priority: ptr("P1")}); err != nil {
				t.Errorf("priority = %v, want success", err)
			}
			if _, err := e.s.AddComment(ctx, "agent", id, model.CreateCommentInput{Body: "hello"}); err != nil {
				t.Errorf("AddComment = %v, want success", err)
			}
		})
	}
}

func TestChatBodyRuleUsesNewestRefinement(t *testing.T) {
	t.Parallel()
	e := newChatRulesEnv(t)
	if _, err := e.s.DB().Exec(`INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
		SELECT 'r1', id, 'succeeded', 'o', title, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z' FROM tasks WHERE number = 1`); err != nil {
		t.Fatal(err)
	}
	if _, err := e.s.DB().Exec(`INSERT INTO refinements (id, task_id, state, actor, base_title, started_at, created_at, updated_at)
		SELECT 'r2', id, 'failed', 'o', title, '2026-01-03T00:00:00Z', '2026-01-03T00:00:00Z', '2026-01-03T00:00:00Z' FROM tasks WHERE number = 1`); err != nil {
		t.Fatal(err)
	}
	ctx := WithAgentSession(t.Context(), e.about.ID)
	if _, err := e.s.UpdateTask(ctx, "agent", mustDisplayID(t, "MOD-1"), model.UpdateTaskInput{Body: ptr("x")}); err != nil {
		t.Errorf("older unapplied proposal must not block: %v", err)
	}
}

func TestApplyRefinementIgnoresChatRule(t *testing.T) {
	t.Parallel()
	e := newChatRulesEnv(t)
	if _, err := e.s.DB().Exec(`INSERT INTO refinements (id, task_id, state, actor, base_title, proposed_title, proposed_body, started_at, created_at, updated_at)
		SELECT 'r1', id, 'succeeded', 'o', title, 'refined', 'refined body', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z' FROM tasks WHERE number = 1`); err != nil {
		t.Fatal(err)
	}
	ctx := WithAgentSession(t.Context(), e.about.ID)
	got, err := e.s.ApplyRefinement(ctx, "owner", mustDisplayID(t, "MOD-1"), "r1")
	if err != nil || got.Title != "refined" {
		t.Errorf("ApplyRefinement = %+v, %v", got, err)
	}
}
