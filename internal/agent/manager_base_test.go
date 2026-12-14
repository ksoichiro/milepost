package agent_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func mustID(t *testing.T, s string) model.DisplayID {
	t.Helper()
	id, err := model.ParseDisplayID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func gitOut(t *testing.T, repo string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// prerequisiteBranch makes MOD-2 block MOD-1 and gives MOD-2 a branch with one
// commit, recorded with its tip. It returns the tip.
func prerequisiteBranch(t *testing.T, e *startEnv) string {
	t.Helper()
	ctx := t.Context()
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "prerequisite"}); err != nil {
		t.Fatal(err)
	}
	pre, dep := mustID(t, "MOD-2"), mustID(t, "MOD-1")
	if err := e.st.LinkTasks(ctx, "tester", pre, dep, "blocks"); err != nil {
		t.Fatal(err)
	}
	gitOut(t, e.repo, "switch", "-q", "-c", "prereq")
	if err := os.WriteFile(filepath.Join(e.repo, "b.txt"), []byte("b\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitOut(t, e.repo, "add", ".")
	gitOut(t, e.repo, "commit", "-q", "-m", "prereq work")
	tip := gitOut(t, e.repo, "rev-parse", "HEAD")
	gitOut(t, e.repo, "switch", "-q", "main")
	if _, err := e.st.RecordBranch(ctx, "tester", pre, model.RecordBranchInput{Branch: "prereq", HeadSHA: tip}); err != nil {
		t.Fatal(err)
	}
	return tip
}

func TestScheduledStartBranchesFromPrerequisite(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	tip := prerequisiteBranch(t, e)
	id := mustID(t, "MOD-1")
	a, err := e.m.Start(t.Context(), "milepost-auto-start", id, agent.StartInput{Prompt: "x", Trigger: model.AgentTriggerSchedule})
	if err != nil {
		t.Fatal(err)
	}
	if a.BaseCommit != tip {
		t.Errorf("BaseCommit = %s, want the prerequisite's tip %s", a.BaseCommit, tip)
	}
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if n := len(d.Comments); n != 1 || !strings.HasSuffix(d.Comments[0].Body, " Branched from `prereq` (MOD-2).") {
		t.Errorf("comments = %+v", d.Comments)
	}
}

func TestScheduledStartWaitsForPrerequisiteBranch(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "prerequisite"}); err != nil {
		t.Fatal(err)
	}
	if err := e.st.LinkTasks(t.Context(), "tester", mustID(t, "MOD-2"), mustID(t, "MOD-1"), "blocks"); err != nil {
		t.Fatal(err)
	}
	_, err := e.m.Start(t.Context(), "milepost-auto-start", mustID(t, "MOD-1"), agent.StartInput{Prompt: "x", Trigger: model.AgentTriggerSchedule})
	if !errors.Is(err, store.ErrConflict) {
		t.Errorf("err = %v, want ErrConflict", err)
	}
}

func TestManualStartBaseBranch(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	tip := prerequisiteBranch(t, e)
	if _, err := startTask(t, e, agent.StartInput{Prompt: "x", BaseBranch: "main"}); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a branch of no prerequisite: err = %v, want ErrInvalid", err)
	}
	a, err := startTask(t, e, agent.StartInput{Prompt: "x", BaseBranch: "prereq"})
	if err != nil {
		t.Fatal(err)
	}
	if a.BaseCommit != tip {
		t.Errorf("BaseCommit = %s, want %s", a.BaseCommit, tip)
	}
}

func TestManualStartWithoutBaseUsesMain(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	prerequisiteBranch(t, e)
	a, err := startTask(t, e, agent.StartInput{Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if head := gitOut(t, e.repo, "rev-parse", "HEAD"); a.BaseCommit != head {
		t.Errorf("BaseCommit = %s, want main %s", a.BaseCommit, head)
	}
}
