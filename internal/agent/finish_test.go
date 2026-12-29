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
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/preview"
	"github.com/ksoichiro/milepost/internal/store"
)

// fakeGitHub reports the statuses it was given and records merges. A URL
// without a status is unknown to it.
type fakeGitHub struct {
	mu       sync.Mutex
	status   map[string]agent.PRStatus
	viewErr  map[string]error
	mergeErr map[string]error
	merged   []string
	// methods are the merge methods of merged, in the same order.
	methods []string
	// block, when set, holds every Merge until it is closed.
	block chan struct{}
	// mergePanic, when set, makes Merge of that URL panic.
	mergePanic string
	// mergeCommit is what MergeCommit reports for every PR, "" for none.
	mergeCommit string
	// heads are the head commits GitHub reports for a PR whose status has none.
	heads map[string]string
	// files are the changed files Files reports per PR URL.
	files map[string][]string
	// filesErr makes Files of a PR URL fail.
	filesErr map[string]error
}

func (f *fakeGitHub) Files(_ context.Context, u string) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.filesErr[u]; err != nil {
		return nil, err
	}
	return f.files[u], nil
}

func (f *fakeGitHub) View(_ context.Context, u string) (agent.PRStatus, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if err := f.viewErr[u]; err != nil {
		return agent.PRStatus{}, err
	}
	s, ok := f.status[u]
	if !ok {
		return agent.PRStatus{}, fmt.Errorf("%w: %s", store.ErrNotFound, u)
	}
	if s.HeadSHA == "" {
		s.HeadSHA = f.heads[u]
	}
	return s, nil
}

func (f *fakeGitHub) Merge(_ context.Context, u, method string) error {
	if f.block != nil {
		<-f.block
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if u == f.mergePanic {
		panic("merge exploded")
	}
	if err := f.mergeErr[u]; err != nil {
		return err
	}
	f.merged = append(f.merged, u)
	f.methods = append(f.methods, method)
	s := f.status[u]
	s.State, s.Mergeable, s.Reason = "MERGED", false, agent.ReasonMerged
	f.status[u] = s
	return nil
}

func open(n int64, mergeable bool) agent.PRStatus {
	s := agent.PRStatus{Number: n, Title: "PR", State: "OPEN", Mergeable: mergeable, Author: "owner", Owner: "owner"}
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
	gh := &fakeGitHub{status: map[string]agent.PRStatus{}, viewErr: map[string]error{}, mergeErr: map[string]error{}, heads: map[string]string{}}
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
	// The PR head is the session branch's tip at link time, as after a push.
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if s.ID == agentID || (branch != "" && s.Branch == branch) {
			// A finished session's worktree is gone, so it has no head to report.
			if head, err := exec.Command("git", "-C", s.WorktreePath, "rev-parse", "HEAD").Output(); err == nil {
				e.gh.heads[prURLOf(n)] = strings.TrimSpace(string(head))
			}
		}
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

	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)}, "")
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

func TestFinishRecordsOwnerMergeCommit(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	const prMerge = "4444444444444444444444444444444444444444"
	e.gh.mergeCommit = prMerge

	if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)}, ""); err != nil {
		t.Fatal(err)
	}
	// The Merged view leaves the merge out of what needs a review.
	if got, err := e.st.OwnerMergedCommits(t.Context(), "MOD", []string{prMerge}); err != nil || !got[prMerge] {
		t.Errorf("owner merged commits = %v, %v; want %s", got, err, prMerge)
	}
}

func TestFinishMergeFailureChangesNothing(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.mergeErr[prURLOf(1)] = errors.New("boom")
	before, _ := e.st.GetTask(t.Context(), e.id)

	_, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "")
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

	var mu sync.Mutex
	var got []model.AgentAttention
	e.st.SetAgentNotifier(func(a model.AgentAttention) {
		mu.Lock()
		defer mu.Unlock()
		got = append(got, a)
	})

	res, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{e.a.WorktreePath}; !slices.Equal(res.KeptWorktrees, want) {
		t.Errorf("kept = %v, want %v", res.KeptWorktrees, want)
	}
	d, _ := e.st.GetTask(t.Context(), e.id)
	if last := d.Comments[len(d.Comments)-1].Body; !strings.Contains(last, e.a.WorktreePath) || strings.Contains(last, e.b.WorktreePath) {
		t.Errorf("comment = %q", last)
	}
	waitFor(t, "owner told", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return slices.ContainsFunc(got, func(a model.AgentAttention) bool {
			return a.Badge == "worktree_kept" && strings.Contains(a.Reason, e.a.WorktreePath)
		})
	})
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

func TestFinishUnknownStatusChangesNothing(t *testing.T) {
	e := newFinishEnv(t)
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, "Nope"); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("Finish = %v, want ErrInvalid", err)
	}
	if got := e.state(t, e.a.ID); got == model.AgentFinished {
		t.Error("a rejected finish finished the session")
	}
}

func TestFinishMovesToChosenStatus(t *testing.T) {
	e := newFinishEnv(t)
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "Canceled")
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.StatusName != "Canceled" {
		t.Errorf("status = %s", res.Task.StatusName)
	}
}

func TestFinishWithoutMerging(t *testing.T) {
	e := newFinishEnv(t)
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "")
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
	head, err := exec.Command("git", "-C", e.a.WorktreePath, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	e.gh.set(1, agent.PRStatus{Number: 1, State: "MERGED", Reason: agent.ReasonMerged, HeadSHA: strings.TrimSpace(string(head))})
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, ""); err != nil {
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
		if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1), u}, ""); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Finish with %s: err = %v", u, err)
		}
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("merged %v", e.gh.merged)
	}
}

func TestFinishBlockedByOpenPR(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, false))
	// Merging only the mergeable one leaves the other open, and merging
	// nothing leaves both open: neither may finish, and nothing is merged.
	for _, merge := range [][]string{{prURLOf(1)}, nil} {
		_, err := e.m.Finish(t.Context(), "tester", e.id, merge, "")
		if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), prURLOf(2)) {
			t.Errorf("Finish(%v): err = %v", merge, err)
		}
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("merged %v", e.gh.merged)
	}
}

func TestFinishIgnoresPRsThatAreNotConfirmedOpen(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.a.ID)
	e.gh.set(1, agent.PRStatus{Number: 1, State: "CLOSED", Reason: agent.ReasonClosed})
	// gh could not check this one: it must not block finishing (design 4.10).
	e.gh.viewErr[prURLOf(2)] = errors.New("gh is down")
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, ""); err != nil {
		t.Fatal(err)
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

// git names a worktree by its resolved path, and the session keeps the path
// under the configured root.
func TestPreviewURLThroughASymlink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	port, _ := strconv.Atoi(u.Port())
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	real, link := filepath.Join(dir, "real"), filepath.Join(dir, "link")
	if err := os.MkdirAll(filepath.Join(real, "mod", "mod-1"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	reg := preview.Registry{Root: t.TempDir()}
	if err := reg.Save(preview.Entry{Name: "mod-1", Worktree: filepath.Join(real, "mod", "mod-1"), Port: port, PID: os.Getpid()}); err != nil {
		t.Fatal(err)
	}
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.Previews = reg }, nil)

	if got := e.m.PreviewURL(filepath.Join(link, "mod", "mod-1")); got == nil {
		t.Error("no preview for the worktree under a symlinked root")
	}
	if got := e.m.PreviewURL(filepath.Join(link, "mod", "mod-2")); got != nil {
		t.Errorf("preview of another worktree = %s", *got)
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

func TestFinishPartialMergeRecordsMerged(t *testing.T) {
	e := partialEnv(t)
	before, _ := e.st.GetTask(t.Context(), e.id)

	job, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)}, "", "")
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for job.State == model.AgentJobRunning {
		if time.Now().After(deadline) {
			t.Fatal("the job did not end")
		}
		time.Sleep(10 * time.Millisecond)
		if job, err = e.st.GetAgentJob(t.Context(), job.ID); err != nil {
			t.Fatal(err)
		}
	}
	if job.State != model.AgentJobFailed || !slices.Equal(job.Merged, []string{prURLOf(1)}) || !strings.Contains(job.Error, prURLOf(2)) {
		t.Errorf("job = %+v", job)
	}
	after, _ := e.st.GetTask(t.Context(), e.id)
	// One comment from the merge step and one from the job's failure.
	if len(after.Comments) != len(before.Comments)+2 || after.StatusName != before.StatusName {
		t.Fatalf("comments %d -> %d, status %s -> %s", len(before.Comments), len(after.Comments), before.StatusName, after.StatusName)
	}
	c := after.Comments[len(after.Comments)-2].Body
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
	if _, err := e.m.Finish(t.Context(), "tester", e.id, list, ""); !errors.Is(err, agent.ErrMergeFailed) {
		t.Fatalf("first try: %v", err)
	}
	delete(e.gh.mergeErr, prURLOf(2))
	res, err := e.m.Finish(t.Context(), "tester", e.id, list, "")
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

func TestContinueReusesKeptWorktree(t *testing.T) {
	e := newFinishEnv(t)
	wip := e.a.WorktreePath + "/wip.txt"
	if err := os.WriteFile(wip, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.KeptWorktrees, []string{e.a.WorktreePath}) || e.state(t, e.a.ID) != model.AgentFinished {
		t.Fatalf("kept = %v, state %s", res.KeptWorktrees, e.state(t, e.a.ID))
	}

	if err := e.m.Send(t.Context(), e.a.ID, "follow up", nil); err != nil {
		t.Fatal(err)
	}
	got, err := e.st.GetAgentSession(t.Context(), e.a.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.WorktreePath != e.a.WorktreePath || got.Branch != e.a.Branch || got.BaseCommit != e.a.BaseCommit ||
		got.State == model.AgentFinished || got.FinishedAt != nil {
		t.Errorf("session = %+v, was %+v", got, e.a)
	}
	if _, err := os.Stat(wip); err != nil {
		t.Errorf("the kept work is gone: %v", err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, e.a.ID, "Resumed "+e.a.ConversationID) })
}

func TestFinishCandidatesListUncheckablePR(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.b.ID)
	e.gh.viewErr[prURLOf(1)] = errors.New("gh pr view: HTTP 502: Bad Gateway\n(more detail)")
	e.gh.set(2, open(2, true))

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prURLOf(1), prURLOf(2)}; !slices.Equal(urls(got), want) {
		t.Fatalf("candidates = %v, want %v", urls(got), want)
	}
	if got[0].Mergeable || got[0].Reason != "Could not check: gh pr view: HTTP 502: Bad Gateway" {
		t.Errorf("uncheckable = %+v", got[0])
	}
	if !got[1].Mergeable {
		t.Errorf("checkable = %+v", got[1])
	}
	// The other pull request still merges, and the unchecked one is refused.
	if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)}, ""); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("Finish with the unchecked PR: %v", err)
	}
	if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(2)}, ""); err != nil {
		t.Errorf("Finish with the checked PR: %v", err)
	}
}

// orphanEnv has one running session whose host this manager did not start,
// as after a server restart. The test plays the host: it polls for commands
// and, on stop, runs exit (if set) after a delay.
type orphanEnv struct {
	*startEnv
	sid, path string
	id        model.DisplayID
	gotStop   atomic.Bool
}

func newOrphanEnv(t *testing.T, stopGrace time.Duration, exit func(e *orphanEnv)) *orphanEnv {
	t.Helper()
	e := &orphanEnv{startEnv: newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.StartedAt = time.Now().Add(-time.Hour)
		c.StopGrace = stopGrace
	}, nil)}
	ctx := t.Context()
	wt, err := (agent.Worktrees{Root: e.root}).Create(ctx, e.repo, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	e.id, _ = model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", e.id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: wt.Path, Branch: wt.Branch, BaseCommit: wt.BaseCommit, Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	e.sid, e.path = a.ID, wt.Path
	running, now := model.AgentRunning, time.Now()
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &running, HostSeenAt: &now}); err != nil {
		t.Fatal(err)
	}
	hostCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		for hostCtx.Err() == nil {
			cmds, err := e.m.PollCommands(hostCtx, e.sid, 50*time.Millisecond)
			if err != nil {
				return
			}
			for _, c := range cmds {
				_ = e.m.AckCommand(hostCtx, e.sid, c.ID)
				if c.Kind == "stop" && !e.gotStop.Swap(true) && exit != nil {
					time.Sleep(200 * time.Millisecond)
					exit(e)
					return
				}
			}
		}
	}()
	return e
}

func TestFinishWaitsForUnknownHostExit(t *testing.T) {
	var existedAtExit atomic.Bool
	e := newOrphanEnv(t, 5*time.Second, func(e *orphanEnv) {
		_, err := os.Stat(e.path)
		existedAtExit.Store(err == nil)
		_, _ = e.m.AppendEvents(context.Background(), e.sid, []model.AgentEvent{
			{Seq: 1, Source: "host", Type: "host/exit", Payload: json.RawMessage(`{"code":0,"reason":"stop"}`)}})
	})
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !e.gotStop.Load() {
		t.Error("the host got no stop")
	}
	if !existedAtExit.Load() {
		t.Error("the worktree was removed before the host exited")
	}
	if len(res.KeptWorktrees) != 0 {
		t.Errorf("kept = %v", res.KeptWorktrees)
	}
	if _, err := os.Stat(e.path); !os.IsNotExist(err) {
		t.Errorf("worktree remains: %v", err)
	}
}

func TestFinishKeepsWorktreeWhenUnknownHostStaysAlive(t *testing.T) {
	e := newOrphanEnv(t, 300*time.Millisecond, nil)
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if !e.gotStop.Load() {
		t.Error("the host got no stop")
	}
	if !slices.Equal(res.KeptWorktrees, []string{e.path}) {
		t.Errorf("kept = %v, want %v", res.KeptWorktrees, []string{e.path})
	}
	if _, err := os.Stat(e.path); err != nil {
		t.Errorf("worktree was removed under a live host: %v", err)
	}
	if got := e.state(t, e.sid); got != model.AgentFinished {
		t.Errorf("state = %s", got)
	}
}

func TestFinishRestartsSiblingWatches(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	// MOD-2 has a live session owning pull request 5, whose watch ended.
	if _, err := e.st.CreateTask(t.Context(), "tester", "MOD", model.CreateTaskInput{Title: "sibling"}); err != nil {
		t.Fatal(err)
	}
	other, _ := model.ParseDisplayID("MOD-2")
	if _, err := e.st.CreateAgentSession(t.Context(), "tester", other, model.NewAgentSession{
		ConversationID: "22222222-2222-2222-2222-222222222222", Branch: "fuda/other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.LinkPullRequest(t.Context(), "tester", other, model.LinkPullRequestInput{URL: prURLOf(5), Branch: "fuda/other"}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.st.DB().Exec(`UPDATE pull_requests SET watch_until = ?`,
		time.Now().Add(-time.Hour).UTC().Format("2006-01-02T15:04:05.000000000Z07:00")); err != nil {
		t.Fatal(err)
	}

	if _, err := e.m.Finish(t.Context(), "tester", e.id, []string{prURLOf(1)}, ""); err != nil {
		t.Fatal(err)
	}
	d, err := e.st.GetTask(t.Context(), other)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.PullRequests) != 1 || !d.PullRequests[0].Watching {
		t.Errorf("sibling pull requests = %+v, want watched again", d.PullRequests)
	}
}

func TestMergeLeavesSessionsAndStatusAlone(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, e.b.Branch, "")
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, true))
	before, _ := e.st.GetTask(t.Context(), e.id)

	res, err := e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1)}, "")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{prURLOf(1)}; !slices.Equal(e.gh.merged, want) || !slices.Equal(res.Merged, want) {
		t.Errorf("merged = %v, result %v", e.gh.merged, res.Merged)
	}
	if res.Task.StatusName != before.StatusName {
		t.Errorf("status %s -> %s", before.StatusName, res.Task.StatusName)
	}
	if last := res.Task.Comments[len(res.Task.Comments)-1].Body; last != "Merged "+prURLOf(1)+" from agent sessions." {
		t.Errorf("comment = %q", last)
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

func TestMergeRejectsBadInputBeforeMerging(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, "", e.a.ID)
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, false))
	for _, list := range [][]string{nil, {}, {prURLOf(1), prURLOf(9)}, {prURLOf(1), prURLOf(2)}} {
		if _, err := e.m.Merge(t.Context(), "tester", e.id, list, ""); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("Merge(%v) err = %v, want ErrInvalid", list, err)
		}
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("merged %v", e.gh.merged)
	}
}

func TestMergePartialFailureReportsMerged(t *testing.T) {
	e := partialEnv(t)
	before, _ := e.st.GetTask(t.Context(), e.id)

	_, err := e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)}, "")
	var fe *agent.FinishError
	if !errors.Is(err, agent.ErrMergeFailed) || !errors.As(err, &fe) || !slices.Equal(fe.Merged, []string{prURLOf(1)}) {
		t.Fatalf("err = %v", err)
	}
	after, _ := e.st.GetTask(t.Context(), e.id)
	if len(after.Comments) != len(before.Comments)+1 || after.StatusName != before.StatusName {
		t.Fatalf("comments %d -> %d, status %s -> %s", len(before.Comments), len(after.Comments), before.StatusName, after.StatusName)
	}
	if c := after.Comments[len(after.Comments)-1].Body; !strings.Contains(c, prURLOf(1)) || !strings.Contains(c, prURLOf(2)) {
		t.Errorf("comment = %q", c)
	}
	for _, s := range []*model.AgentSession{e.a, e.b} {
		if got := e.state(t, s.ID); got != model.AgentStopped {
			t.Errorf("state = %s", got)
		}
	}
}

func TestMergeRetryAfterPartialMergeSkipsMerged(t *testing.T) {
	e := partialEnv(t)
	list := []string{prURLOf(1), prURLOf(2)}
	if _, err := e.m.Merge(t.Context(), "tester", e.id, list, ""); !errors.Is(err, agent.ErrMergeFailed) {
		t.Fatalf("first try: %v", err)
	}
	delete(e.gh.mergeErr, prURLOf(2))
	res, err := e.m.Merge(t.Context(), "tester", e.id, list, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Merged, list) || !slices.Equal(e.gh.merged, list) {
		t.Errorf("merged = %v, gh merged %v", res.Merged, e.gh.merged)
	}
}

func TestMergeRetryWithEverythingMergedAddsNoComment(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	list := []string{prURLOf(1)}
	if _, err := e.m.Merge(t.Context(), "tester", e.id, list, ""); err != nil {
		t.Fatal(err)
	}
	before, _ := e.st.GetTask(t.Context(), e.id)

	res, err := e.m.Merge(t.Context(), "tester", e.id, list, "")
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Merged, list) || !slices.Equal(e.gh.merged, list) {
		t.Errorf("merged = %v, gh merged %v", res.Merged, e.gh.merged)
	}
	if len(res.Task.Comments) != len(before.Comments) {
		t.Errorf("comments %d -> %d, want no new comment", len(before.Comments), len(res.Task.Comments))
	}
}

func TestFinishWithNothingToDoChangesNothing(t *testing.T) {
	e := newFinishEnv(t)
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, ""); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	// Every session is finished now, so a second finish has nothing to do.
	before, err := e.st.GetTask(ctx, e.id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Finish(ctx, "tester", e.id, nil, ""); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("finish of finished sessions = %v, want ErrInvalid", err)
	}
	// A task without any session takes the same path.
	if _, err := e.st.CreateTask(ctx, "tester", "MOD", model.CreateTaskInput{Title: "no sessions"}); err != nil {
		t.Fatal(err)
	}
	emptyID, _ := model.ParseDisplayID("MOD-2")
	if _, err := e.m.Finish(ctx, "tester", emptyID, nil, ""); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("finish without sessions = %v, want ErrInvalid", err)
	}
	after, err := e.st.GetTask(ctx, e.id)
	if err != nil {
		t.Fatal(err)
	}
	if after.StatusName != before.StatusName || len(after.Comments) != len(before.Comments) {
		t.Errorf("status %s -> %s, comments %d -> %d", before.StatusName, after.StatusName, len(before.Comments), len(after.Comments))
	}
}

func TestFinishAfterMergeOnlyFinishesWithoutMerging(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1)}, ""); err != nil {
		t.Fatal(err)
	}
	res, err := e.m.Finish(t.Context(), "tester", e.id, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if res.Task.StatusCategory != model.CategoryDone || e.state(t, e.a.ID) != model.AgentFinished {
		t.Errorf("category %s, state %s", res.Task.StatusCategory, e.state(t, e.a.ID))
	}
}

func TestStartRecordsSessionBranchWithoutTip(t *testing.T) {
	e := newFinishEnv(t)
	d, err := e.st.GetTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Branches) != 2 {
		t.Fatalf("branches = %+v", d.Branches)
	}
	for i, s := range []*model.AgentSession{e.a, e.b} {
		b := d.Branches[i]
		if b.Branch != s.Branch || b.HeadSHA != "" || b.AgentID != s.ID {
			t.Errorf("branch %d = %+v, want %s of session %s with no tip", i, b, s.Branch, s.ID)
		}
	}
}

func TestFinishRecordsBranchTipBeforeRemoval(t *testing.T) {
	e := newFinishEnv(t)
	tip, err := exec.Command("git", "-C", e.b.WorktreePath, "rev-parse", "HEAD").Output()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(e.b.WorktreePath); !os.IsNotExist(err) {
		t.Fatalf("worktree still there: %v", err)
	}
	d, err := e.st.GetTask(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range d.Branches {
		if b.Branch == e.b.Branch {
			found = true
			if b.HeadSHA != strings.TrimSpace(string(tip)) {
				t.Errorf("head sha = %q, want %q", b.HeadSHA, strings.TrimSpace(string(tip)))
			}
		}
	}
	if !found {
		t.Errorf("branch %s not recorded: %+v", e.b.Branch, d.Branches)
	}
}

func TestMergeUsesMergeMethodPrecedence(t *testing.T) {
	e := newFinishEnv(t)
	ctx := t.Context()
	setProject := func(m string) {
		t.Helper()
		if _, err := e.st.UpdateProject(ctx, "tester", "MOD", model.UpdateProjectInput{MergeMethod: &m}); err != nil {
			t.Fatal(err)
		}
	}
	// Each case merges PR 1 again on a fresh fake status.
	cases := []struct {
		name            string
		global, project string
		request, want   string
	}{
		{"default is merge", "", "", "", "merge"},
		{"server-wide", "squash", "", "", "squash"},
		{"project beats server-wide", "squash", "rebase", "", "rebase"},
		{"request beats project", "squash", "rebase", "merge", "merge"},
	}
	for _, c := range cases {
		if err := e.st.SetMergeMethod(ctx, "tester", c.global); err != nil {
			t.Fatal(err)
		}
		setProject(c.project)
		e.gh.mu.Lock()
		e.gh.merged, e.gh.methods = nil, nil
		e.gh.mu.Unlock()
		e.link(t, 1, "", e.a.ID)
		e.gh.set(1, open(1, true))
		if _, err := e.m.Merge(ctx, "tester", e.id, []string{prURLOf(1)}, c.request); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if !slices.Equal(e.gh.methods, []string{c.want}) {
			t.Errorf("%s: methods = %v, want [%s]", c.name, e.gh.methods, c.want)
		}
	}
}

func TestMergeRejectsUnknownMethodBeforeMerging(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, open(1, true))
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1)}, "ff-only"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("Merge err = %v, want ErrInvalid", err)
	}
	if _, err := e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", "ff-only"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("StartFinish err = %v, want ErrInvalid", err)
	}
	if len(e.gh.merged) != 0 {
		t.Errorf("merged = %v, want none", e.gh.merged)
	}
	// The failed StartFinish released the task lock.
	if _, err := e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1)}, ""); err != nil {
		t.Errorf("Merge after the refusal: %v", err)
	}
}

func TestFinishKeepsBranchWithCommitsOutsideMergedPR(t *testing.T) {
	e := newFinishEnv(t)
	git := func(args ...string) string {
		t.Helper()
		full := append([]string{"-C", e.a.WorktreePath, "-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)
		out, err := exec.Command("git", full...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	head := git("rev-parse", "HEAD")
	if err := os.WriteFile(e.a.WorktreePath+"/late.txt", []byte("late\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("add", ".")
	git("commit", "-q", "-m", "unpushed")

	e.link(t, 1, "", e.a.ID)
	e.gh.set(1, agent.PRStatus{Number: 1, State: "MERGED", Reason: agent.ReasonMerged, HeadSHA: head})
	if _, err := e.m.Finish(t.Context(), "tester", e.id, nil, ""); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(e.branches(t), e.a.Branch+"\n") {
		t.Error("branch with a commit outside the merged PR was deleted")
	}
}

func TestFinishPullRequestNeedsConfirmationForInstructionFiles(t *testing.T) {
	e := newFinishEnv(t)
	e.link(t, 1, "", e.a.ID)
	e.link(t, 2, e.b.Branch, "")
	e.gh.set(1, open(1, true))
	e.gh.set(2, open(2, true))
	e.gh.files = map[string][]string{prURLOf(1): {"main.go", ".claude/settings.json"}, prURLOf(2): {"main.go"}}

	got, err := e.m.FinishCandidates(t.Context(), e.id)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{".claude/settings.json"}; !slices.Equal(got[0].InstructionFiles, want) || !got[0].Mergeable {
		t.Errorf("first = %+v", got[0])
	}
	if got[1].InstructionFiles == nil || len(got[1].InstructionFiles) != 0 {
		t.Errorf("second InstructionFiles = %#v, want empty and not nil", got[1].InstructionFiles)
	}

	_, err = e.m.StartFinish(t.Context(), "tester", e.id, []string{prURLOf(1), prURLOf(2)}, "", "")
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), ".claude/settings.json") {
		t.Fatalf("err = %v, want ErrInvalid naming the file", err)
	}
	if len(e.gh.merged) != 0 {
		t.Fatalf("merged %v before the confirmation", e.gh.merged)
	}
	if _, err = e.m.Merge(t.Context(), "tester", e.id, []string{prURLOf(1)}, "", agent.ConfirmInstructionChanges()); err != nil {
		t.Fatal(err)
	}
	if want := []string{prURLOf(1)}; !slices.Equal(e.gh.merged, want) {
		t.Errorf("merged = %v, want %v", e.gh.merged, want)
	}
}

// MergeCommit makes fakeGitHub an agent.PRMergeCommit.
func (f *fakeGitHub) MergeCommit(context.Context, string) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.mergeCommit, nil
}
