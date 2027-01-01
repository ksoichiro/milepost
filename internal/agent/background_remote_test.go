package agent

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func (r *remoteRig) wantPlace(m *Manager, want bool) {
	r.Helper()
	pl, err := m.StartPlace(r.Context(), run1(), model.AgentBackendClaude)
	r.must(err)
	if !pl.Remote || pl.RunnerID != r.runnerID || (pl.Away == "") != want {
		r.Fatalf("place = %+v, want one that can start: %v", pl, want)
	}
}

func TestBackgroundWorkKnowsWhenTheRunnerIsAway(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	due := model.AgentResumeCandidate{SessionID: a.ID, Task: run1()}
	restart := due
	restart.Restart = true
	pr := func() error {
		c, err := m.TaskPRClient(t.Context(), r.task().ID)
		if err == nil && c == nil {
			t.Fatal("the server's own gh was offered")
		}
		return err
	}

	r.wantPlace(m, true)
	if m.ResumePlace(t.Context(), due).Away != "" || m.ResumePlace(t.Context(), restart).Away != "" {
		t.Fatal("a resume waits for a runner that is there")
	}
	r.must(pr())

	r.away(stop)
	r.wantPlace(m, false)
	if m.ResumePlace(t.Context(), due).Away == "" || m.ResumePlace(t.Context(), restart).Away == "" {
		t.Fatal("a resume does not wait for the runner")
	}
	if err := pr(); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("pull request client: %v", err)
	}

	// Until sessions may be on runners, all of it is the server's own work.
	m.cfg.RemoteSessions = false
	if pl, err := m.StartPlace(t.Context(), run1(), model.AgentBackendClaude); err != nil || pl.Remote || m.ResumePlace(t.Context(), due).Away != "" {
		t.Fatalf("place = %+v, %v", pl, err)
	}
	if c, err := m.TaskPRClient(t.Context(), r.task().ID); c != nil || err != nil {
		t.Fatalf("client = %v, %v", c, err)
	}
}

func TestStartIsNotWaitedForForever(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	m.cfg.RemoteStartWait = 50 * time.Millisecond
	a, err := m.Start(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	if a.State != model.AgentStarting {
		t.Fatalf("state = %s", a.State)
	}
	r.start()
	r.wantStarted(h)
}

// Only one of the start and its caller tells the owner about a failure.
func TestFailedStartIsToldOnce(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		wait     time.Duration
		comments int
	}{"the caller waits": {0, 0}, "the caller left": {50 * time.Millisecond, 1}} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, h := sessionRig(t)
			h.silent = true
			m.cfg.StartWait, m.cfg.RemoteStartWait = 500*time.Millisecond, c.wait
			r.start()
			_, err := m.Start(t.Context(), "test", run1(), StartInput{Prompt: "go"})
			if (err != nil) != (c.comments == 0) {
				t.Fatalf("Start: %v", err)
			}
			eventually(t, "start failed", func() bool { s, _ := r.startJob(); return s == model.AgentJobFailed })
			if n, _ := r.comments("Start failed: "); n != c.comments {
				t.Fatalf("%d comments, want %d", n, c.comments)
			}
		})
	}
}

func TestStoreReadsTheRepositoryOfTheRunner(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	r.st.SetGitSource(m.GitSource)
	_, err := r.st.RecordBranch(t.Context(), "test", run1(), model.RecordBranchInput{Branch: a.Branch, AgentID: a.ID})
	r.must(err)
	overview := func() *model.ProjectBranches {
		out, err := r.st.ListProjectBranches(t.Context(), "RUN", "", 0)
		r.must(err)
		return out
	}

	if out := overview(); out.Error != "" || out.RepoPath != r.repo || len(out.Branches) != 1 {
		t.Fatalf("branches = %+v", out)
	}
	graph, err := r.st.ProjectBranchGraph(t.Context(), "RUN", 0)
	r.must(err)
	if graph.Error != "" || len(graph.Commits) == 0 {
		t.Fatalf("graph = %+v", graph)
	}
	if b := r.task().Branches; len(b) != 1 || b[0].Merge.Error != "" || b[0].Merge.Tip == "" {
		t.Fatalf("branches of the task = %+v", b)
	}

	r.away(stop)
	if out := overview(); !strings.Contains(out.Error, "studio") {
		t.Fatalf("the branch list does not name the runner: %q", out.Error)
	}
	list, err := r.st.ProjectMerged(t.Context(), "RUN", "", "", "")
	r.must(err)
	if !strings.Contains(list.Error, "studio") {
		t.Fatalf("the merged view does not name the runner: %q", list.Error)
	}
	_, err = r.st.PutMergedReview(t.Context(), "test", "RUN", "abc1234", model.PutMergedReviewInput{Verdict: "ok"})
	if !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("merge review: %v", err)
	}
	if b := r.task().Branches; len(b) != 1 || b[0].Merge.Error == "" {
		t.Fatalf("branches of the task = %+v", b)
	}
}

// Each read is a job, and a page that is open asks for the list all day.
func TestProjectListDoesNotMakeAJobPerCall(t *testing.T) {
	t.Parallel()
	r, m, _, _, _ := runningSession(t, false)
	r.st.SetGitSource(m.GitSource)
	for range 5 {
		_, err := r.st.ListProjectSummaries(t.Context(), false)
		r.must(err)
	}
	var n int
	r.must(r.st.DB().QueryRowContext(t.Context(), `SELECT count(*) FROM runner_jobs WHERE kind = ?`, model.RunnerJobGitReadMergedSHAs).Scan(&n))
	if n != 1 {
		t.Fatalf("%d jobs for five lists, want 1", n)
	}
}
