package store

import (
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
)

func TestRunningWork(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"agent task", "refine task", "scan task", "finished task"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	mustProject(t, s, "INBOX")
	if _, err := setInbox(t, s, "INBOX", true); err != nil {
		t.Fatal(err)
	}
	mustTask(t, s, "INBOX", model.CreateTaskInput{Title: "sort task"})
	if _, err := s.CreateInboxSort(t.Context(), "owner", mustDisplayID(t, "INBOX-1"), "claude"); err != nil {
		t.Fatal(err)
	}
	_, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendClaude, WorktreePath: "/tmp/wt", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateAgentJob(t.Context(), "owner", mustDisplayID(t, "MOD-4"), model.AgentJobFinish, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.StartRefinement(t.Context(), "owner", mustDisplayID(t, "MOD-2")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRelationScan(t.Context(), "owner", mustDisplayID(t, "MOD-3"), "claude"); err != nil {
		t.Fatal(err)
	}
	sc, err := s.CreateRelationScan(t.Context(), "owner", mustDisplayID(t, "MOD-4"), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.FailRelationScan(t.Context(), sc.ID, "boom"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.CreateRefineAnalysis(t.Context(), "owner", "MOD", model.AnalysisManual, "claude", 0, 0); err != nil {
		t.Fatal(err)
	}

	got, err := s.RunningWork(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		model.WorkAgentSession:   "MOD-1",
		model.WorkAgentJob:       "MOD-4",
		model.WorkRefine:         "MOD-2",
		model.WorkRelationScan:   "MOD-3",
		model.WorkRefineAnalysis: "",
		model.WorkInboxSort:      "INBOX-1",
	}
	if len(got) != len(want) {
		t.Fatalf("RunningWork = %+v, want one of each kind and not the failed scan", got)
	}
	for _, w := range got {
		if id, ok := want[w.Kind]; !ok || w.TaskID != id {
			t.Errorf("unexpected %+v", w)
		}
	}
}

// The host of a running or idle session is a detached process that outlives a
// server restart, so such a session is not work the restart would interrupt.
func TestRunningWorkSkipsSessionsWithAHost(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	a, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendClaude, WorktreePath: "/tmp/wt", Prompt: "Go"})
	if err != nil {
		t.Fatal(err)
	}
	for _, state := range []string{"running", "idle", "requires_action"} {
		if _, err := s.db.Exec(`UPDATE agent_sessions SET state = ? WHERE id = ?`, state, a.ID); err != nil {
			t.Fatal(err)
		}
		got, err := s.RunningWork(t.Context())
		if err != nil || len(got) != 0 {
			t.Errorf("state %s: RunningWork = %+v, %v; want none", state, got, err)
		}
	}
}

// Work that runs through the runner queue goes on after the restart.
func TestRunningWorkSkipsWorkOnARunner(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	mustTask(t, s, "MOD", model.CreateTaskInput{Title: "x"})
	sc, err := s.CreateRelationScan(t.Context(), "owner", mustDisplayID(t, "MOD-1"), "claude")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SaveRunnerWork(t.Context(), model.RunnerWork{Key: model.RunnerWorkScan + "/" + sc.ID, State: []byte(`{}`)}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.RunningWork(t.Context()); err != nil || len(got) != 0 {
		t.Errorf("RunningWork = %+v, %v; want nothing", got, err)
	}
}
