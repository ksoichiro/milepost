package store

import (
	"slices"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func setAutoMergeMode(t *testing.T, s *Store, prefix, mode string) {
	t.Helper()
	if _, err := s.UpdateProject(t.Context(), "tester", prefix, model.UpdateProjectInput{AutoMerge: &mode}); err != nil {
		t.Fatal(err)
	}
}

func TestAutoMergeTasksListsStoppedSessionsOfEnabledProjects(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustProject(t, s, "OFF")
	for range 3 {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	}
	mustTask(t, s, "OFF", model.CreateTaskInput{Title: "x"})
	setAutoMergeMode(t, s, "MOD", model.AutoMergeDocsTests)

	stopped := newSession(t, s, "MOD-1")
	setState(t, s, stopped.ID, model.AgentStopped)
	// A second stopped session of the same task lists it once.
	again := newSession(t, s, "MOD-1")
	setState(t, s, again.ID, model.AgentStopped)
	idle := newSession(t, s, "MOD-2")
	setState(t, s, idle.ID, model.AgentIdle)
	failed := newSession(t, s, "MOD-3")
	setState(t, s, failed.ID, model.AgentFailed)
	off := newSession(t, s, "OFF-1")
	setState(t, s, off.ID, model.AgentStopped)

	got, err := s.AutoMergeTasks(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.DisplayID{mustDisplayID(t, "MOD-1")}; !slices.Equal(got, want) {
		t.Errorf("tasks = %v, want %v", got, want)
	}

	got, err = s.AutoMergeTasks(t.Context(), again.ID)
	if err != nil || len(got) != 1 || got[0].String() != "MOD-1" {
		t.Errorf("tasks of %s = %v, %v", again.ID, got, err)
	}
	if got, err := s.AutoMergeTasks(t.Context(), idle.ID); err != nil || len(got) != 0 {
		t.Errorf("tasks of an idle session = %v, %v", got, err)
	}
}

func TestAutoMergeTasksSkipsSessionsStoppedByIdleTimeout(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for range 2 {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	}
	setAutoMergeMode(t, s, "MOD", model.AutoMergeDocsTests)

	// The timeout only frees resources, so it is not the owner ending the work.
	timedOut := newSession(t, s, "MOD-1")
	mustAppend(t, s, timedOut.ID, stateEvent(1, "idle"), hostExit(2, `{"code":-1,"reason":"idle_timeout"}`))
	// A session stopped by the timeout and later stopped by the owner counts.
	resumed := newSession(t, s, "MOD-2")
	mustAppend(t, s, resumed.ID, stateEvent(1, "idle"), hostExit(2, `{"code":-1,"reason":"idle_timeout"}`))
	setState(t, s, resumed.ID, model.AgentRunning)
	mustAppend(t, s, resumed.ID, stateEvent(3, "idle"), hostExit(4, `{"code":0}`))

	got, err := s.AutoMergeTasks(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.DisplayID{mustDisplayID(t, "MOD-2")}; !slices.Equal(got, want) {
		t.Errorf("tasks = %v, want %v", got, want)
	}
	if got, err := s.AutoMergeTasks(t.Context(), timedOut.ID); err != nil || len(got) != 0 {
		t.Errorf("tasks of the timed-out session = %v, %v", got, err)
	}
}

func TestSetAgentAttentionByWritesActorOrNoComment(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "y"})
	a := newSession(t, s, "MOD-1")
	b := newSession(t, s, "MOD-2")

	if err := s.SetAgentAttentionBy(t.Context(), "milepost-auto-merge", a.ID, "Auto-merge checks failed", "why"); err != nil {
		t.Fatal(err)
	}
	cs, err := s.ListComments(t.Context(), mustDisplayID(t, "MOD-1"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cs) != 1 || cs[0].Actor != "milepost-auto-merge" || cs[0].Body != "why" {
		t.Errorf("comments = %+v", cs)
	}

	if err := s.SetAgentAttentionBy(t.Context(), "milepost-auto-merge", b.ID, "Auto-merge failed", ""); err != nil {
		t.Fatal(err)
	}
	if got := sessionState(t, s, b.ID).Attention; got != "Auto-merge failed" {
		t.Errorf("attention = %q", got)
	}
	if cs, err := s.ListComments(t.Context(), mustDisplayID(t, "MOD-2")); err != nil || len(cs) != 0 {
		t.Errorf("comments = %+v, %v; want none", cs, err)
	}
}
