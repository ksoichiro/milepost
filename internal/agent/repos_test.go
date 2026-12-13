package agent_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// restoringRepos stands in for the repos manager: it "clones" a missing
// repository by moving a saved copy back.
type restoringRepos struct {
	mu     sync.Mutex
	saved  string
	calls  []string
	refuse error
}

func (r *restoringRepos) EnsureCheckout(_ context.Context, p *model.Project) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, p.Prefix)
	if r.refuse != nil {
		return r.refuse
	}
	if _, err := os.Stat(*p.RepoPath); err == nil {
		return nil
	}
	return os.Rename(r.saved, *p.RepoPath)
}

// moveRepoAway removes the project's checkout as a new machine would lack it,
// keeping a copy for restoringRepos.
func moveRepoAway(t *testing.T, e *startEnv, r *restoringRepos) {
	t.Helper()
	r.saved = filepath.Join(t.TempDir(), "saved")
	if err := os.Rename(e.repo, r.saved); err != nil {
		t.Fatal(err)
	}
}

func TestStartClonesMissingCheckoutFirst(t *testing.T) {
	r := &restoringRepos{}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.Repos = r }, hostSpawner(t))
	moveRepoAway(t, e, r)
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if a.State == model.AgentFailed || len(r.calls) == 0 {
		t.Errorf("state = %s, calls = %v", a.State, r.calls)
	}
}

func TestStartReportsCloneFailure(t *testing.T) {
	r := &restoringRepos{refuse: errors.New("git clone failed: no access")}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.Repos = r }, hostSpawner(t))
	if _, err := startTask(t, e, agent.StartInput{Prompt: "hello"}); err == nil || err.Error() != "git clone failed: no access" {
		t.Fatalf("Start = %v, want the clone failure", err)
	}
}

func TestStartChatClonesMissingCheckoutFirst(t *testing.T) {
	r := &restoringRepos{}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.Repos = r }, hostSpawner(t))
	moveRepoAway(t, e, r)
	a, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "hi"})
	if err != nil {
		t.Fatal(err)
	}
	if a.Kind != model.AgentKindChat || len(r.calls) == 0 {
		t.Errorf("session = %+v, calls = %v", a, r.calls)
	}
	// Without a project the manager does not ask.
	if _, err := e.m.StartChat(t.Context(), "tester", "NONE", agent.ChatInput{Prompt: "hi"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown project = %v", err)
	}
}
