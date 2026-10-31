package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/preview"
	"github.com/ksoichiro/fuda/internal/store"
)

// fakeGitHub reports the statuses it was given and records merges. A URL
// without a status is unknown to it.
type fakeGitHub struct {
	mu       sync.Mutex
	status   map[string]agent.PRStatus
	mergeErr map[string]error
	merged   []string
}

func (f *fakeGitHub) View(_ context.Context, u string) (agent.PRStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	s, ok := f.status[u]
	if !ok {
		return agent.PRStatus{}, fmt.Errorf("%w: %s", store.ErrNotFound, u)
	}
	return s, nil
}

func (f *fakeGitHub) Merge(_ context.Context, u string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.mergeErr[u]; err != nil {
		return err
	}
	f.merged = append(f.merged, u)
	s := f.status[u]
	s.State, s.Mergeable, s.Reason = "MERGED", false, agent.ReasonMerged
	f.status[u] = s
	return nil
}

func open(n int64, mergeable bool) agent.PRStatus {
	s := agent.PRStatus{Number: n, Title: "PR", State: "OPEN", Mergeable: mergeable}
	if !mergeable {
		s.Reason = agent.ReasonChecksFailing
	}
	return s
}

func prURLOf(n int) string { return "https://github.com/o/r/pull/" + strconv.Itoa(n) }

// withURL fills in the URL, which the real gh path takes from the argument.
func (f *fakeGitHub) set(n int, s agent.PRStatus) {
	s.URL = prURLOf(n)
	f.status[s.URL] = s
}

type finishEnv struct {
	*startEnv
	gh   *fakeGitHub
	a, b *model.AgentSession
	id   model.DisplayID
}

// newFinishEnv has two stopped sessions on MOD-1.
func newFinishEnv(t *testing.T) *finishEnv {
	t.Helper()
	gh := &fakeGitHub{status: map[string]agent.PRStatus{}, mergeErr: map[string]error{}}
	e := newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) { c.GitHub = gh }, hostSpawner(t))
	a := startStopped(t, e)
	b, err := startTask(t, e, agent.StartInput{Prompt: "second"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, b.ID) == model.AgentIdle })
	e.m.Stop(b.ID)
	waitFor(t, "stopped", func() bool { return e.state(t, b.ID) == model.AgentStopped })
	id, _ := model.ParseDisplayID("MOD-1")
	return &finishEnv{startEnv: e, gh: gh, a: a, b: b, id: id}
}

func (e *finishEnv) link(t *testing.T, n int, branch, agentID string) {
	t.Helper()
	if _, err := e.st.LinkPullRequest(t.Context(), "tester", e.id, model.LinkPullRequestInput{URL: prURLOf(n), Branch: branch, AgentID: agentID}); err != nil {
		t.Fatal(err)
	}
}

func (e *finishEnv) branches(t *testing.T) string {
	t.Helper()
	out, err := exec.Command("git", "-C", e.repo, "branch", "--format=%(refname:short)").Output()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

func urls(ps []agent.PRStatus) []string {
	out := []string{}
	for _, p := range ps {
		out = append(out, p.URL)
	}
	return out
}

func TestFinishCandidatesFromAllSessions(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)       // recorded with the first session's ID
	e.link(t, 2, e.b.Branch, "")   // found by the second session's branch
	e.link(t, 3, "", e.b.ID)       // closed
	e.link(t, 4, "elsewhere", "x") // no session of this task
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, false))
	e.gh.set(3, agent.PRStatus{Number: 3, State: "CLOSED", Reason: agent.ReasonClosed})
	e.gh.set(4, open(4, true))

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prURLOf(1), prURLOf(2)}; !slices.Equal(urls(got), want) {
		t.Fatalf("candidates = %v, want %v", urls(got), want)
	}
	if !got[0].Mergeable || got[1].Mergeable || got[1].Reason != agent.ReasonChecksFailing {
		t.Errorf("candidates = %+v", got)
	}
}

func TestFinishMergesThenCleansUp(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, e.b.Branch, "")
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, true))

	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prURLOf(1), prURLOf(2)}; !slices.Equal(e.gh.merged, want) || !slices.Equal(res.Merged, want) {
		t.Errorf("merged = %v, result %v", e.gh.merged, res.Merged)
	}
	if len(res.KeptWorktrees) != 0 {
		t.Errorf("kept = %v", res.KeptWorktrees)
	}
	if res.Task.StatusCategory != model.CategoryDone {
		t.Errorf("task category = %s", res.Task.StatusCategory)
	}
	last := res.Task.Comments[len(res.Task.Comments)-1].Body
	if want := fmt.Sprintf("Finished with agent sessions: merged %s, %s.", prURLOf(1), prURLOf(2)); last != want {
		t.Errorf("comment = %q", last)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got != model.AgentFinished {
			t.Errorf("state = %s", got)
		}
		if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
			t.Errorf("worktree %s still there: %v", s.WorktreePath, err)
		}
		if strings.Contains(e.branches(t), s.Branch+"\n") {
			t.Errorf("branch %s still there", s.Branch)
		}
	}
}

func TestFinishMergeFailureChangesNothing(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.mergeErr[prURLOf(1)] = errors.New("boom")
	before, _ := e.st.GetTask(t.Context(), e.id)

	_, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)})
	if !errors.Is(err, agent.ErrMergeFailed) {
		t.Fatalf("err = %v", err)
	}
	after, _ := e.st.GetTask(t.Context(), e.id)
	if after.StatusName != before.StatusName || len(after.Comments) != len(before.Comments) {
		t.Errorf("task changed: %s -> %s", before.StatusName, after.StatusName)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got != model.AgentStopped {
			t.Errorf("state = %s", got)
		}
		if _, err := os.Stat(s.WorktreePath); err != nil {
			t.Errorf("worktree gone: %v", err)
		}
	}
}

func TestFinishKeepsDirtyWorktree(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	if err := os.WriteFile(e.a.WorktreePath+"/wip.txt", []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)})
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{e.a.WorktreePath}; !slices.Equal(res.KeptWorktrees, want) {
		t.Errorf("kept = %v, want %v", res.KeptWorktrees, want)
	}
	if got := e.state(t, e.a.ID); got != model.AgentFinished {
		t.Errorf("state = %s", got)
	}
	if _, err := os.Stat(e.a.WorktreePath); err != nil {
		t.Errorf("dirty worktree removed: %v", err)
	}
	if !strings.Contains(e.branches(t), e.a.Branch+"\n") {
		t.Errorf("branch of the kept worktree was deleted")
	}
	if _, err := os.Stat(e.b.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("clean worktree not removed: %v", err)
	}
}

func TestFinishWithoutMerging(t *testing.T) {
	e := newFinishEnv(t)
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Merged) != 0 || len(e.gh.merged) != 0 {
		t.Errorf("merged %v", res.Merged)
	}
	if last := res.Task.Comments[len(res.Task.Comments)-1].Body; last != "Finished with agent sessions without merging." {
		t.Errorf("comment = %q", last)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
			t.Errorf("worktree %s still there", s.WorktreePath)
		}
		if !strings.Contains(e.branches(t), s.Branch+"\n") {
			t.Errorf("branch %s was deleted without a merged PR", s.Branch)
		}
	}
}

func TestFinishDeletesBranchOfAlreadyMergedPR(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, agent.PRStatus{Number: 1, State: "MERGED", Reason: agent.ReasonMerged})
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(e.branches(t), e.a.Branch+"\n") {
		t.Error("branch of the merged PR was kept")
	}
	if !strings.Contains(e.branches(t), e.b.Branch+"\n") {
		t.Error("branch without a PR was deleted")
	}
}

func TestFinishRejectsUnlistedAndUnmergeable(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, false))
	for _, u := range []string{prURLOf(9), prURLOf(2)} {
		if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1), u}); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Finish with %s: err = %v", u, err)
		}
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("merged %v", e.gh.merged)
	}
}

func TestPreviewURLFromRegistry(t *testing.T) {
	root := t.TempDir()
	reg := preview.Registry{Root: root}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/wt/api/v1/health" {
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	if err := reg.Save(preview.Entry{Name: "wt", Worktree: "/w/wt", Port: port, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	if err := reg.Save(preview.Entry{Name: "dead", Worktree: "/w/dead", Port: port, PID: 999999}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FUDA_PREVIEW_ORIGIN", "")
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.Previews = reg }, nil)

	got := e.m.PreviewURL("/w/wt")
	if want := fmt.Sprintf("http://127.0.0.1:%d/wt/", port); got == nil || *got != want {
		t.Errorf("PreviewURL = %v, want %s", got, want)
	}
	if got := e.m.PreviewURL("/w/dead"); got != nil {
		t.Errorf("dead preview = %s", *got)
	}
	if got := e.m.PreviewURL("/w/none"); got != nil {
		t.Errorf("unknown worktree = %s", *got)
	}
}

// partialEnv has two mergeable PRs where the second merge fails.
func partialEnv(t *testing.T) *finishEnv {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.b.ID)
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, true))
	e.gh.mergeErr[prURLOf(2)] = errors.New("boom")
	return e
}

func TestFinishPartialMergeReportsMerged(t *testing.T) {
	e := partialEnv(t)
	before, _ := e.st.GetTask(t.Context(), e.id)

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/api/v1/tasks/MOD-1/finish",
		strings.NewReader(fmt.Sprintf(`{"merge":[%q,%q]}`, prURLOf(1), prURLOf(2))))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+testToken)
	e.handler.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d: %s", rec.Code, rec.Body)
	}
	var body struct {
		Detail string   `json:"detail"`
		Merged []string `json:"merged"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(body.Merged, []string{prURLOf(1)}) || !strings.Contains(body.Detail, prURLOf(2)) {
		t.Errorf("body = %+v", body)
	}
	after, _ := e.st.GetTask(t.Context(), e.id)
	if len(after.Comments) != len(before.Comments)+1 || after.StatusName != before.StatusName {
		t.Fatalf("comments %d -> %d, status %s -> %s", len(before.Comments), len(after.Comments), before.StatusName, after.StatusName)
	}
	c := after.Comments[len(after.Comments)-1].Body
	if !strings.Contains(c, prURLOf(1)) || !strings.Contains(c, prURLOf(2)) {
		t.Errorf("comment = %q", c)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got != model.AgentStopped {
			t.Errorf("state = %s", got)
		}
		if _, err := os.Stat(s.WorktreePath); err != nil {
			t.Errorf("worktree gone: %v", err)
		}
	}
}

func TestFinishRetryAfterPartialMerge(t *testing.T) {
	e := partialEnv(t)
	list := []string{prURLOf(1), prURLOf(2)}
	if _, err := e.m.Finish(t.Context(), "tester", e.id, list); !errors.Is(err, agent.ErrMergeFailed) {
		t.Fatalf("first try: %v", err)
	}
	delete(e.gh.mergeErr, prURLOf(2))
	res, err := e.m.Finish(t.Context(), "tester", e.id, list)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Merged, list) || !slices.Equal(e.gh.merged, list) {
		t.Errorf("merged = %v, gh merged %v", res.Merged, e.gh.merged)
	}
	if got := e.state(t, e.a.ID); got != model.AgentFinished {
		t.Errorf("state = %s", got)
	}
	// The branch of the already merged PR goes too.
	if strings.Contains(e.branches(t), e.a.Branch+"\n") {
		t.Error("branch of the PR merged earlier was kept")
	}
}
