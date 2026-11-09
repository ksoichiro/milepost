package store

import (
	"testing"

	"github.com/ksoichiro/fuda/internal/model"
)

func TestRunningWork(t *testing.T) {
	t.Parallel()
	s := newTestStore(t)
	mustProject(t, s, "MOD")
	for _, title := range []string{"agent task", "refine task", "scan task", "finished task"} {
		mustTask(t, s, "MOD", model.CreateTaskInput{Title: title})
	}
	if _, err := s.CreateAgentSession(t.Context(), "owner", mustDisplayID(t, "MOD-1"), model.NewAgentSession{
		Backend: model.AgentBackendClaude, WorktreePath: "/tmp/wt", Prompt: "Go"}); err != nil {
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
		model.WorkRefine:         "MOD-2",
		model.WorkRelationScan:   "MOD-3",
		model.WorkRefineAnalysis: "",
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
