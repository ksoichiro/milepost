package store

import (
	"errors"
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

func TestAutoCloseTasksListsSessionsAtRestOfEnabledProjects(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	on := true
	for _, p := range []string{"MOD", "OFF"} {
		mustProject(t, s, p)
		for range 4 {
			mustTask(t, s, p, model.CreateTaskInput{Title: "x"})
		}
	}
	if _, err := s.UpdateProject(t.Context(), "tester", "MOD", model.UpdateProjectInput{AutoCloseMerged: &on}); err != nil {
		t.Fatal(err)
	}
	states := map[string]model.AgentState{"MOD-1": model.AgentIdle, "MOD-2": model.AgentStopped,
		"MOD-3": model.AgentRunning, "OFF-1": model.AgentIdle}
	ids := map[string]string{}
	for task, state := range states {
		a := newSession(t, s, task)
		setState(t, s, a.ID, state)
		ids[task] = a.ID
	}

	got, err := s.AutoCloseTasks(t.Context(), "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []model.DisplayID{mustDisplayID(t, "MOD-1"), mustDisplayID(t, "MOD-2")}; !slices.Equal(got, want) {
		t.Errorf("tasks = %v, want %v", got, want)
	}
	if got, err := s.AutoCloseTasks(t.Context(), ids["MOD-2"]); err != nil || len(got) != 1 || got[0].String() != "MOD-2" {
		t.Errorf("tasks of a session = %v, %v", got, err)
	}
	if got, err := s.AutoCloseTasks(t.Context(), ids["OFF-1"]); err != nil || len(got) != 0 {
		t.Errorf("tasks of a project without the setting = %v, %v", got, err)
	}

	done := "Done"
	if _, err := s.UpdateTask(t.Context(), "tester", mustDisplayID(t, "MOD-2"), model.UpdateTaskInput{Status: &done}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.AutoCloseTasks(t.Context(), ""); err != nil || len(got) != 1 {
		t.Errorf("tasks after one was closed = %v, %v", got, err)
	}
}

func TestLastOwnerMessageAtAndTaskDisplayID(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	task := mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a := newSession(t, s, "MOD-1")
	if at, err := s.LastOwnerMessageAt(t.Context(), task.ID); err != nil || !at.IsZero() {
		t.Errorf("without a message = %v, %v", at, err)
	}
	mustAppend(t, s, a.ID, model.AgentEvent{Seq: 1, Source: "owner", Type: "user", Payload: []byte(`{}`)}, stateEvent(2, "idle"))
	evs, err := s.AgentEvents(t.Context(), a.ID, 0, 10)
	if err != nil || len(evs) != 2 {
		t.Fatalf("events = %v, %v", evs, err)
	}
	if at, err := s.LastOwnerMessageAt(t.Context(), task.ID); err != nil || !at.Equal(evs[0].CreatedAt) {
		t.Errorf("message at %v, %v, want %v", at, err, evs[0].CreatedAt)
	}
	if id, err := s.TaskDisplayID(t.Context(), task.ID); err != nil || id.String() != "MOD-1" {
		t.Errorf("display ID = %v, %v", id, err)
	}
	if _, err := s.TaskDisplayID(t.Context(), "none"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown task: %v", err)
	}
}
