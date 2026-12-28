package store

import (
	"slices"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// A project can have its repository only on a runner.
func TestAutoStartNeedsARepositorySomewhere(t *testing.T) {
	e := newRunnerEnv(t)
	e.online("studio")
	if _, err := e.s.CreateProject(e.ctx, "test", model.CreateProjectInput{Prefix: "FAR", Name: "Far"}); err != nil {
		t.Fatal(err)
	}
	mustTask(t, e.s, "FAR", model.CreateTaskInput{Title: "a", Status: ptr("Todo")})
	on := func() error {
		_, err := e.s.UpdateProject(e.ctx, "test", "FAR", model.UpdateProjectInput{AgentAutoStart: ptr(true)})
		return err
	}
	runners := func(list ...model.ProjectRunnerInput) {
		t.Helper()
		_, err := e.s.SetProjectRunners(e.ctx, "test", "FAR", list)
		e.must(err)
	}

	e.wantErr(on(), ErrInvalid, "needs a repo_path or a runner with a path")
	runners(model.ProjectRunnerInput{Runner: "studio", RepoPath: "/work/far"})
	e.must(on())
	if got := candidateIDs(t, e.s, time.Now()); !slices.Equal(got, []string{"FAR-1"}) {
		t.Fatalf("candidates = %v", got)
	}
	runners()
	if got := candidateIDs(t, e.s, time.Now()); len(got) != 0 {
		t.Fatalf("candidates without a runner = %v", got)
	}
}
