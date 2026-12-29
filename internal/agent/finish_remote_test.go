package agent

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const prURL = "https://github.com/o/r/pull/7"

// runningSession is a rig with a session on its runner, whose pull request is
// linked when pr is set. The runner works until stop is called.
func runningSession(t *testing.T, pr bool) (r *remoteRig, m *Manager, h *fakeHosts, a model.AgentSession, stop func()) {
	t.Helper()
	r, m, h = sessionRig(t)
	stop = r.start()
	_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	r.wantStarted(h)
	a = r.task().AgentSessions[0]
	if pr {
		_, err = r.st.LinkPullRequest(t.Context(), "test", run1(), model.LinkPullRequestInput{URL: prURL, Branch: a.Branch, AgentID: a.ID})
		r.must(err)
	}
	return r, m, h, a, stop
}

// away is a runner that has not been heard of for long.
func (r *remoteRig) away(stop func()) {
	stop()
	r.longGone()
}

// newServer is a new process of the server on the same database.
func (r *remoteRig) newServer() *Manager {
	r.Helper()
	_ = r.st.Close()
	st, err := store.Open(r.Context(), r.db)
	r.must(err)
	r.Cleanup(func() { _ = st.Close() })
	r.st = st
	m := r.manager()
	_, err = st.FailRunningAgentJobs(r.Context(), "restarted")
	r.must(err)
	r.must(m.ResumeWork(r.Context()))
	return m
}

// ended waits for the end of the newest job of the kind and returns it.
func (r *remoteRig) ended(kind string) model.AgentJob {
	r.Helper()
	var out model.AgentJob
	id := run1()
	eventually(r.T, kind+" ended", func() bool {
		jobs, err := r.st.ListAgentJobs(r.Context(), model.AgentJobFilter{Task: &id})
		r.must(err)
		for _, j := range jobs {
			if j.Kind == kind {
				out = j
				return j.State != model.AgentJobRunning
			}
		}
		return false
	})
	return out
}

// comments returns how many comments begin with start, and the last of them.
func (r *remoteRig) comments(start string) (int, string) {
	r.Helper()
	n, last := 0, ""
	for _, c := range r.task().Comments {
		if strings.HasPrefix(c.Body, start) {
			n, last = n+1, c.Body
		}
	}
	return n, last
}

func (r *remoteRig) finish(m *Manager, merge ...string) model.AgentJob {
	r.Helper()
	_, err := m.StartFinish(r.Context(), "test", run1(), merge, "", "")
	r.must(err)
	return r.ended(model.AgentJobFinish)
}

// wantCleaned checks that a finished session left nothing.
func (r *remoteRig) wantCleaned(h *fakeHosts, a model.AgentSession) {
	r.Helper()
	if s := r.task().AgentSessions[0].State; s != model.AgentFinished || isDir(a.WorktreePath) || h.running() != 0 {
		r.Fatalf("session %s, worktree there %v, %d hosts", s, isDir(a.WorktreePath), h.running())
	}
	open, err := r.st.OpenRunnerCleanups(r.Context())
	r.must(err)
	if len(open) != 0 {
		r.Fatalf("open cleanups: %+v", open)
	}
}

func TestRemoteFinish(t *testing.T) {
	t.Parallel()
	r, m, h, a, _ := runningSession(t, true)
	job := r.finish(m, prURL)
	if job.State != model.AgentJobSucceeded || len(job.Merged) != 1 || r.gh.merges != 1 {
		t.Fatalf("job = %+v, %d merges", job, r.gh.merges)
	}
	r.wantCleaned(h, a)
	eventually(t, "runner jobs released", func() bool { return r.keyed(remoteWorkPrefix) == 0 })
}

// keyed counts the kept jobs whose key begins with prefix.
func (r *remoteRig) keyed(prefix string) int {
	r.Helper()
	var n int
	r.must(r.st.DB().QueryRowContext(r.Context(), `SELECT count(*) FROM runner_jobs WHERE substr(key, 1, ?) = ? AND released_at IS NULL`, len(prefix), prefix).Scan(&n))
	return n
}

func TestRemoteFinishKeepsChanges(t *testing.T) {
	t.Parallel()
	r, m, _, a, _ := runningSession(t, false)
	r.must(os.WriteFile(filepath.Join(a.WorktreePath, "new.txt"), []byte("x"), 0o600))
	job := r.finish(m)
	if job.State != model.AgentJobSucceeded || len(job.KeptWorktrees) != 1 || !isDir(a.WorktreePath) {
		t.Fatalf("job = %+v, worktree there %v", job, isDir(a.WorktreePath))
	}
	if open, err := r.st.OpenRunnerCleanups(t.Context()); err != nil || len(open) != 0 {
		t.Fatalf("open = %+v, %v", open, err)
	}
}

func TestRemoteFinishWithoutTheRunner(t *testing.T) {
	t.Parallel()
	r, m, h, a, stop := runningSession(t, false)
	r.away(stop)
	job := r.finish(m)
	if job.State != model.AgentJobSucceeded || len(job.KeptWorktrees) != 0 {
		t.Fatalf("job = %+v", job)
	}
	if s := r.task().AgentSessions[0].State; s != model.AgentFinished {
		t.Fatalf("session %s", s)
	}
	if _, c := r.comments(finishedComment); !strings.Contains(c, "removed when their runner is back: `"+a.WorktreePath+"`") {
		t.Fatalf("comment = %q", c)
	}
	r.start()
	m.CleanRunners(t.Context())
	r.wantCleaned(h, a)
}

// The closing comment promised that the worktree would go. When it has to stay,
// the task says so once.
func TestRemoteCleanupNamesWhatItKeeps(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	r.must(os.WriteFile(filepath.Join(a.WorktreePath, "new.txt"), []byte("x"), 0o600))
	r.away(stop)
	r.finish(m)
	r.start()
	m.CleanRunners(t.Context())
	m.CleanRunners(t.Context())
	if n, c := r.comments(keptComment); n != 1 || !strings.Contains(c, a.WorktreePath) || !isDir(a.WorktreePath) {
		t.Fatalf("%d comments, last %q, worktree there %v", n, c, isDir(a.WorktreePath))
	}
}

func TestRemoteAbandonWithoutTheRunner(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	stop := r.start()
	_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Trigger: model.AgentTriggerSchedule})
	r.must(err)
	r.wantStarted(h)
	a := r.task().AgentSessions[0]
	r.away(stop)
	r.must(m.AbandonStart(t.Context(), "test", a.ID))
	if n := len(r.task().AgentSessions); n != 0 {
		t.Fatalf("%d sessions", n)
	}
	r.start()
	m.CleanRunners(t.Context())
	if isDir(a.WorktreePath) || h.running() != 0 {
		t.Fatalf("worktree there %v, %d hosts", isDir(a.WorktreePath), h.running())
	}
}

// reach returns a channel that is closed when the runner takes a job of kind.
func (r *remoteRig) reach(kind string) <-chan struct{} {
	reached := make(chan struct{})
	var once sync.Once
	r.during = func(j model.RunnerClaimedJob) fate {
		if j.Kind == kind {
			once.Do(func() { close(reached) })
		}
		return answers
	}
	return reached
}

// A merge must happen once and its record must be written, also when the server
// ends while the runner merges.
func TestRemoteMergesOutliveTheServer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, kind, comment string
		run                 func(ctx context.Context, r *remoteRig, m *Manager, a model.AgentSession) error
	}{
		{"finish", model.AgentJobFinish, finishedComment, func(ctx context.Context, _ *remoteRig, m *Manager, _ model.AgentSession) error {
			_, err := m.StartFinish(ctx, "test", run1(), []string{prURL}, "", "")
			return err
		}},
		{"merge", model.AgentJobMerge, mergedComment, func(ctx context.Context, _ *remoteRig, m *Manager, _ model.AgentSession) error {
			go func() { _, _ = m.Merge(ctx, "test", run1(), []string{prURL}, "") }()
			return nil
		}},
		{"auto-merge", model.AgentJobFinish, autoMergedComment, func(ctx context.Context, r *remoteRig, m *Manager, a model.AgentSession) error {
			d := r.task()
			go func() {
				_, _ = m.autoMergeFinish(ctx, run1(), d, []autoMergeCandidate{{PRStatus: PRStatus{URL: prURL, Author: "a", AutoMerge: &AutoMergeEval{}},
					branch: model.TaskBranch{Branch: a.Branch}, tip: "abc"}})
			}()
			return nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			r, m, h, a, stop := runningSession(t, true)
			stop()
			reached := r.reach(model.RunnerJobGHMerge)
			stop = r.start()
			r.must(c.run(t.Context(), r, m, a))
			<-reached
			stop()
			r.during = nil
			r.newServer()
			r.start()
			job := r.ended(c.kind)
			if job.State != model.AgentJobSucceeded || len(job.Merged) != 1 || r.gh.merges != 1 {
				t.Fatalf("job = %+v, %d merges", job, r.gh.merges)
			}
			eventually(t, "comment", func() bool { n, _ := r.comments(c.comment); return n == 1 })
			if c.kind == model.AgentJobFinish {
				r.wantCleaned(h, a)
			} else if s := r.task().AgentSessions[0].State; s == model.AgentFinished {
				t.Fatal("a merge finished the session")
			}
		})
	}
}

// The end of a job may be written on the task and not on the job.
func TestRemoteFinishIsRecordedOnce(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{model.AgentJobFinish, model.AgentJobMerge} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			r, _, _, _, _ := runningSession(t, false)
			job, err := r.st.CreateAgentJob(t.Context(), "test", run1(), kind, []string{prURL}, "")
			r.must(err)
			r.must(r.st.SaveAgentJobPlan(t.Context(), job.ID, finishPlan{ToMerge: []string{prURL}}))
			start := finishedComment
			if kind == model.AgentJobMerge {
				start = mergedComment
			}
			_, err = r.st.AddComment(t.Context(), "test", run1(), model.CreateCommentInput{Body: start + "."})
			r.must(err)
			r.newServer()
			if job := r.ended(kind); job.State != model.AgentJobSucceeded || len(job.Merged) != 1 {
				t.Fatalf("job = %+v", job)
			}
			if n, _ := r.comments(start); n != 1 || r.gh.merges != 0 {
				t.Fatalf("%d comments, %d merges", n, r.gh.merges)
			}
		})
	}
}

// An automatic close goes on after a restart, before and after its finish was
// written, and leaves one record.
func TestAutoCloseGoesOnAfterRestart(t *testing.T) {
	t.Parallel()
	for _, finished := range []bool{false, true} {
		t.Run(map[bool]string{false: "before", true: "after"}[finished]+" the finish", func(t *testing.T) {
			t.Parallel()
			r, _, _, _, stop := runningSession(t, false)
			job, err := r.st.CreateAgentJob(t.Context(), AutoCloseActor, run1(), model.AgentJobFinish, nil, "")
			r.must(err)
			r.must(r.st.SaveAgentJobPlan(t.Context(), job.ID, finishPlan{Closed: closedComment + ": test"}))
			if finished {
				_, err = r.st.AddComment(t.Context(), AutoCloseActor, run1(), model.CreateCommentInput{Body: finishedComment + "."})
				r.must(err)
			}
			stop()
			r.newServer()
			r.start()
			if job := r.ended(model.AgentJobFinish); job.State != model.AgentJobSucceeded {
				t.Fatalf("job = %+v", job)
			}
			eventually(t, "record", func() bool { n, _ := r.comments(closedComment); return n == 1 })
			if n, _ := r.comments(finishedComment); n != 1 {
				t.Errorf("%d finish comments, want one", n)
			}
		})
	}
}

func TestRemoteMergeFailsAfterItsRequest(t *testing.T) {
	t.Parallel()
	r, m, _, _, stop := runningSession(t, true)
	stop()
	reached := r.reach(model.RunnerJobGHMerge)
	r.gh.refuse = "not mergeable"
	r.start()
	ctx, cancel := context.WithCancel(t.Context())
	inner := r.during
	r.during = func(j model.RunnerClaimedJob) fate {
		if j.Kind == model.RunnerJobGHMerge {
			cancel()
		}
		return inner(j)
	}
	if _, err := m.Merge(ctx, "test", run1(), []string{prURL}, ""); err == nil {
		t.Fatal("the merge worked")
	}
	<-reached
	if job := r.ended(model.AgentJobMerge); job.State != model.AgentJobFailed || !strings.Contains(job.Error, "not mergeable") {
		t.Fatalf("job = %+v", job)
	}
	if n, c := r.comments("Merge failed: "); n != 1 {
		t.Fatalf("%d comments, %q", n, c)
	}
}

// No action on a session of a runner may signal a process of the server's
// machine, even when its row names a process ID. The rig fails the test then.
func TestRemoteSessionNeverSignalsHere(t *testing.T) {
	t.Parallel()
	r, m, h, a, stop := runningSession(t, false)
	// Both writes go through the store because the runner may be working, see silent.
	idle, finished, pid := model.AgentIdle, model.AgentFinished, os.Getpid()
	plant := func(seen time.Time) {
		r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &idle, HostPID: &pid, HostSeenAt: &seen}))
	}
	short, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	for _, step := range []struct {
		name string
		seen time.Time
		run  func()
	}{
		{"interrupt", time.Now(), func() { _ = m.Interrupt(short, a.ID) }},
		{"restart", time.Now(), func() { _ = m.Restart(t.Context(), a.ID) }},
		{"rewind", time.Now(), func() { _ = m.Rewind(t.Context(), a.ID, "again", nil, false) }},
		{"stop host", time.Now(), func() { _ = m.StopHost(t.Context(), a.ID) }},
		{"sweep", time.Now().Add(-time.Hour), func() { _ = m.Sweep(t.Context()) }},
		{"finish", time.Now(), func() { r.away(stop); r.finish(m) }},
	} {
		plant(step.seen)
		step.run()
		if t.Failed() {
			t.Fatalf("at %s", step.name)
		}
	}
	plant(time.Now())
	r.start()
	m.CleanRunners(t.Context())
	r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &finished}))
	r.wantCleaned(h, a)
	if r.count(model.RunnerJobSessionStop) == 0 {
		t.Fatal("the runner was not asked to stop the host")
	}
}

func TestFinishAfterTheRunnerWasRevoked(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	r.away(stop)
	r.silent(a.ID)
	_, err := r.st.RevokeRunner(t.Context(), "studio")
	r.must(err)
	for name, err := range map[string]error{
		"send":    m.Send(t.Context(), a.ID, "go on", nil),
		"restart": m.Restart(t.Context(), a.ID),
	} {
		if !errors.Is(err, store.ErrConflict) || !strings.Contains(err.Error(), "runner studio was revoked") {
			t.Errorf("%s: %v", name, err)
		}
	}
	job := r.finish(m)
	if job.State != model.AgentJobSucceeded || !slices.Equal(job.KeptWorktrees, []string{a.WorktreePath}) {
		t.Fatalf("job = %+v", job)
	}
	if s := r.task().AgentSessions[0].State; s != model.AgentFinished {
		t.Fatalf("session %s", s)
	}
	_, c := r.comments(finishedComment)
	if !strings.Contains(c, "The worktree `"+a.WorktreePath+"` is left on the revoked runner studio.") || strings.Contains(c, "Worktrees kept") {
		t.Fatalf("comment = %q", c)
	}
	if !isDir(a.WorktreePath) {
		t.Fatal("the worktree is gone")
	}
}
