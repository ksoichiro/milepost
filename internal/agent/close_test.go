package agent_test

import (
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

func (e *finishEnv) setState(t *testing.T, sid string, s model.AgentState) {
	t.Helper()
	if err := e.st.UpdateAgentSession(t.Context(), sid, model.AgentSessionUpdate{State: &s}); err != nil {
		t.Fatal(err)
	}
}

func (e *finishEnv) setStatus(t *testing.T, name string) {
	t.Helper()
	if _, err := e.st.UpdateTask(t.Context(), "tester", e.id, model.UpdateTaskInput{Status: &name}); err != nil {
		t.Fatal(err)
	}
}

func TestCheckClose(t *testing.T) {
	e := newFinishEnv(t)
	ctx := t.Context()

	if closes, err := e.m.CheckClose(ctx, e.id, "In Progress", false); closes || err != nil {
		t.Errorf("open status: closes = %v, err = %v", closes, err)
	}
	if closes, err := e.m.CheckClose(ctx, e.id, "", false); closes || err != nil {
		t.Errorf("no status: closes = %v, err = %v", closes, err)
	}
	if closes, err := e.m.CheckClose(ctx, e.id, "Nope", false); closes || err != nil {
		t.Errorf("unknown status is left to the update: closes = %v, err = %v", closes, err)
	}
	// Both sessions are stopped: no turn to cut off.
	for _, name := range []string{"Done", "Canceled"} {
		if closes, err := e.m.CheckClose(ctx, e.id, name, false); !closes || err != nil {
			t.Errorf("%s: closes = %v, err = %v", name, closes, err)
		}
	}

	e.setState(t, e.a.ID, model.AgentRunning)
	if closes, err := e.m.CheckClose(ctx, e.id, "Done", false); closes || !errors.Is(err, store.ErrConflict) {
		t.Errorf("running without the flag: closes = %v, err = %v", closes, err)
	}
	if closes, err := e.m.CheckClose(ctx, e.id, "Done", true); !closes || err != nil {
		t.Errorf("running with the flag: closes = %v, err = %v", closes, err)
	}
	// A task that is closed already is not closed again.
	e.setState(t, e.a.ID, model.AgentStopped)
	e.setStatus(t, "Done")
	if closes, err := e.m.CheckClose(ctx, e.id, "Done", false); closes || err != nil {
		t.Errorf("already closed: closes = %v, err = %v", closes, err)
	}
}

func TestCheckCloseWithoutSessions(t *testing.T) {
	e := newFinishEnv(t)
	for _, s := range []*model.AgentSession{e.a, e.b} {
		e.setState(t, s.ID, model.AgentFinished)
	}
	if closes, err := e.m.CheckClose(t.Context(), e.id, "Done", false); closes || err != nil {
		t.Errorf("closes = %v, err = %v", closes, err)
	}
}

func TestCloseCleanupFinishesSessions(t *testing.T) {
	e := newFinishEnv(t)
	e.setStatus(t, "Done")

	e.m.StartCloseCleanup(t.Context(), "tester", e.id, false)
	for _, s := range []*model.AgentSession{e.a, e.b} {
		waitFor(t, "session finished", func() bool { return e.state(t, s.ID) == model.AgentFinished })
		if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
			t.Errorf("worktree %s still there: %v", s.WorktreePath, err)
		}
	}
	d, err := e.st.GetTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if d.StatusName != "Done" {
		t.Errorf("status = %s", d.StatusName)
	}
	last := d.Comments[len(d.Comments)-1].Body
	if last != "Finished the agent sessions because the task was closed." {
		t.Errorf("comment = %q", last)
	}
}

func TestCloseCleanupKeepsDirtyWorktree(t *testing.T) {
	e := newFinishEnv(t)
	if err := os.WriteFile(e.a.WorktreePath+"/wip.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []model.AgentAttention
	e.st.SetAgentNotifier(func(a model.AgentAttention) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})
	e.setStatus(t, "Done")

	e.m.StartCloseCleanup(t.Context(), "tester", e.id, false)
	waitFor(t, "sessions finished", func() bool {
		return e.state(t, e.a.ID) == model.AgentFinished && e.state(t, e.b.ID) == model.AgentFinished
	})
	if _, err := os.Stat(e.a.WorktreePath); err != nil {
		t.Errorf("dirty worktree removed: %v", err)
	}
	if _, err := os.Stat(e.b.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("clean worktree not removed: %v", err)
	}
	d, _ := e.st.GetTask(t.Context(), e.id)
	if last := d.Comments[len(d.Comments)-1].Body; !strings.Contains(last, e.a.WorktreePath) || strings.Contains(last, e.b.WorktreePath) {
		t.Errorf("comment = %q", last)
	}
	waitFor(t, "owner told", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(got, func(a model.AgentAttention) bool { return a.Badge == "worktree_kept" })
	})
}

func TestCloseCleanupSkipsReopenedTask(t *testing.T) {
	e := newFinishEnv(t)
	e.setStatus(t, "In Progress")

	e.m.StartCloseCleanup(t.Context(), "tester", e.id, false)
	// The lock is released when the goroutine ends, so a finish can take it.
	waitFor(t, "cleanup ended", func() bool {
		j, err := e.m.StartFinish(t.Context(), "tester", e.id, nil, "In Progress", "")
		if err != nil {
			return false
		}
		waitFor(t, "finish done", func() bool { return e.job(t, j.ID).State != model.AgentJobRunning })
		return true
	})
	// Only the finish above touched the sessions, and it kept the status.
	if d, _ := e.st.GetTask(t.Context(), e.id); d.StatusName != "In Progress" {
		t.Errorf("status = %s", d.StatusName)
	}
}

func TestCloseCleanupLeavesUnconfirmedTurn(t *testing.T) {
	e := newFinishEnv(t)
	e.setState(t, e.a.ID, model.AgentRunning)
	e.setStatus(t, "Done")

	e.m.StartCloseCleanup(t.Context(), "tester", e.id, false)
	waitFor(t, "skip recorded", func() bool {
		d, _ := e.st.GetTask(t.Context(), e.id)
		return len(d.Comments) > 0 && strings.Contains(d.Comments[len(d.Comments)-1].Body, "turn is in progress")
	})
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got == model.AgentFinished {
			t.Errorf("session %s was finished though a turn was not confirmed", s.ID)
		}
	}
	if _, err := os.Stat(e.a.WorktreePath); err != nil {
		t.Errorf("worktree removed: %v", err)
	}
}

func TestDeleteTaskRemovesWorktrees(t *testing.T) {
	e := newFinishEnv(t)
	res, err := e.m.DeleteTask(t.Context(), "tester", e.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.KeptWorktrees) != 0 {
		t.Errorf("kept = %v", res.KeptWorktrees)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
			t.Errorf("worktree %s still there: %v", s.WorktreePath, err)
		}
	}
	if _, err := e.st.GetTask(t.Context(), e.id); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("task after delete: %v", err)
	}
}

func TestDeleteTaskKeepsDirtyWorktree(t *testing.T) {
	e := newFinishEnv(t)
	if err := os.WriteFile(e.a.WorktreePath+"/wip.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []model.AgentAttention
	e.st.SetAgentNotifier(func(a model.AgentAttention) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})
	res, err := e.m.DeleteTask(t.Context(), "tester", e.id)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.KeptWorktrees, []string{e.a.WorktreePath}) {
		t.Errorf("kept = %v, want only %s", res.KeptWorktrees, e.a.WorktreePath)
	}
	if _, err := os.Stat(e.a.WorktreePath); err != nil {
		t.Errorf("dirty worktree removed: %v", err)
	}
	if _, err := os.Stat(e.b.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("clean worktree not removed: %v", err)
	}
	mu.Lock()
	defer mu.Unlock()
	if !slices.ContainsFunc(got, func(a model.AgentAttention) bool {
		return a.Badge == "worktree_kept" && a.Deleted && strings.Contains(a.Reason, e.a.WorktreePath)
	}) {
		t.Errorf("owner not told: %+v", got)
	}
}

func TestDeleteTaskRefusesTurnInProgress(t *testing.T) {
	e := newFinishEnv(t)
	e.setState(t, e.a.ID, model.AgentRunning)
	if _, err := e.m.DeleteTask(t.Context(), "tester", e.id); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("err = %v, want conflict", err)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if _, err := os.Stat(s.WorktreePath); err != nil {
			t.Errorf("worktree %s removed by a refused delete: %v", s.WorktreePath, err)
		}
	}
	if _, err := e.st.GetTask(t.Context(), e.id); err != nil {
		t.Errorf("task gone: %v", err)
	}
}
