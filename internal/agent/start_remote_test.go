package agent

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// fakeHosts are the host processes of the rig's runner. The agent in one says
// that it is ready as soon as it starts.
type fakeHosts struct {
	r      *remoteRig
	silent bool

	mu    sync.Mutex
	alive map[int]string
	next  int
}

func (h *fakeHosts) spawn(in SessionLaunch) (HostProcess, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.next++
	h.alive[h.next] = in.SessionID
	if !h.silent {
		h.r.ready(in.SessionID)
	}
	return HostProcess{PID: h.next}, nil
}

func (r *remoteRig) ready(sessionID string) {
	if _, err := r.st.AppendAgentEvents(context.Background(), sessionID, []model.AgentEvent{
		{Seq: 1, Source: "claude", Type: "system/init", Payload: []byte(`{}`), CreatedAt: time.Now()}}); err != nil {
		r.Error(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.notify(sessionID)
}

func (h *fakeHosts) started(pid int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.alive[pid], nil
}

func (h *fakeHosts) signal(pid int, _ syscall.Signal) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	delete(h.alive, pid)
	return nil
}

func (h *fakeHosts) running() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.alive)
}

// sessionRig is a rig whose sessions have a manager. The server's own machine
// must not be used: the manager fails the test when it starts or signals a
// process there.
func sessionRig(t *testing.T) (*remoteRig, *Manager, *fakeHosts) {
	t.Helper()
	r := newRemoteRig(t)
	h := &fakeHosts{r: r, alive: map[int]string{}}
	r.exec.Hosts = &HostSet{Dir: t.TempDir(), Spawn: h.spawn, StartTime: h.started, Signal: h.signal, Grace: time.Second}
	_, err := r.st.CreateTask(t.Context(), "test", "RUN", newTaskInput("x"))
	r.must(err)
	return r, r.manager(), h
}

func (r *remoteRig) manager() *Manager {
	m := NewManager(r.st, ManagerConfig{
		Queue: NewQueueWithAckTimeout(time.Second), Worktrees: Worktrees{Root: r.TempDir()}, StartWait: 10 * time.Second,
		StopGrace: time.Second, RemoteSessions: true,
		Spawn: func(string) (HostProcess, error) {
			r.Error("a host was started on the server's machine")
			return HostProcess{}, errors.New("no")
		},
		Kill: func(pid int, _ syscall.Signal) { r.Errorf("process %d of the server's machine was signalled", pid) },
	})
	r.mu.Lock()
	r.notify = m.Notify
	r.mu.Unlock()
	return m
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("still not: %s", what)
		}
	}
}

func run1() model.DisplayID { return mustParse("RUN-1") }

func (r *remoteRig) task() *model.TaskDetail {
	r.Helper()
	d, err := r.st.GetTask(r.Context(), run1())
	r.must(err)
	return d
}

// startJob returns the state and the error of the only agent job.
func (r *remoteRig) startJob() (string, string) {
	r.Helper()
	id := run1()
	jobs, err := r.st.ListAgentJobs(r.Context(), model.AgentJobFilter{Task: &id})
	r.must(err)
	if len(jobs) != 1 {
		r.Fatalf("%d agent jobs", len(jobs))
	}
	return jobs[0].State, jobs[0].Error
}

func (r *remoteRig) wantStarted(h *fakeHosts) {
	r.Helper()
	eventually(r.T, "start done", func() bool { s, _ := r.startJob(); return s != model.AgentJobRunning })
	if s, e := r.startJob(); e != "" {
		r.Fatalf("start job %s: %s", s, e)
	}
	d := r.task()
	a := d.AgentSessions[0]
	if a.RunnerID != r.runnerID || a.HostPID != 0 || !strings.HasPrefix(a.WorktreePath, r.exec.Worktrees.Root) || !isDir(a.WorktreePath) {
		r.Fatalf("session = %+v", a)
	}
	if d.StatusName != "In Progress" || len(d.Comments) != 1 || len(d.Branches) != 1 {
		r.Fatalf("task: %s, %d comments, %d branches", d.StatusName, len(d.Comments), len(d.Branches))
	}
	if h.running() != 1 {
		r.Fatalf("%d hosts", h.running())
	}
}

// wantNothing checks that a canceled start left nothing.
func (r *remoteRig) wantNothing(h *fakeHosts) {
	r.Helper()
	eventually(r.T, "session gone", func() bool { return len(r.task().AgentSessions) == 0 })
	if d := r.task(); d.StatusName != "Backlog" || len(d.Comments) != 0 {
		r.Fatalf("task: %s, comments %+v", d.StatusName, d.Comments)
	}
	if h.running() != 0 {
		r.Fatalf("%d hosts", h.running())
	}
	eventually(r.T, "no worktree left", func() bool {
		es, err := os.ReadDir(r.exec.Worktrees.Root)
		n := 0
		for _, e := range es {
			sub, _ := os.ReadDir(r.exec.Worktrees.Root + "/" + e.Name())
			n += len(sub)
		}
		return errors.Is(err, os.ErrNotExist) || n == 0
	})
}

func TestRemoteStart(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	if acc.Session.RunnerID != "" {
		t.Fatalf("a waiting start is on %q", acc.Session.RunnerID)
	}
	r.start()
	r.wantStarted(h)
	// Nothing is left in the queue for a start that is over.
	if n := r.jobs(); n != 0 {
		t.Fatalf("%d answers are kept", n)
	}
}

func TestRemoteStartCanceledWhileWaiting(t *testing.T) {
	t.Parallel()
	for name, cancel := range map[string]func(*remoteRig, *Manager, string){
		"stop": func(_ *remoteRig, m *Manager, sid string) { m.Stop(sid) },
		"job": func(r *remoteRig, _ *Manager, _ string) {
			var id string
			eventually(r.T, "a waiting job", func() bool {
				jobs, err := r.st.ListRunnerJobs(r.Context(), "", "")
				r.must(err)
				for _, j := range jobs {
					if j.Kind == model.RunnerJobWorktreeCreate {
						id = j.ID
					}
				}
				return id != ""
			})
			_, err := r.st.CancelRunnerJob(r.Context(), id)
			r.must(err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r, m, h := sessionRig(t)
			acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
			r.must(err)
			cancel(r, m, acc.Session.ID)
			r.wantNothing(h)
			r.start()
			if n := r.count(model.RunnerJobWorktreeCreate); n != 0 {
				t.Fatalf("the runner made %d worktrees", n)
			}
		})
	}
}

func TestRemoteStartCanceledOnTheRunner(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{model.RunnerJobWorktreeCreate, model.RunnerJobSessionLaunch} {
		t.Run(kind, func(t *testing.T) {
			r, m, h := sessionRig(t)
			var sid string
			r.during = func(j model.RunnerClaimedJob) fate {
				if j.Kind == kind {
					m.Stop(sid)
				}
				return answers
			}
			acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
			r.must(err)
			sid = acc.Session.ID
			r.start()
			r.wantNothing(h)
		})
	}
}

// TestRemoteStartOutlivesTheServer stops the server at each step of a start.
func TestRemoteStartOutlivesTheServer(t *testing.T) {
	t.Parallel()
	for _, at := range []string{"", model.RunnerJobWorktreeCreate, model.RunnerJobSessionLaunch} {
		t.Run("at "+at, func(t *testing.T) {
			r, m, h := sessionRig(t)
			if at != "" {
				reached := make(chan struct{})
				var once sync.Once
				r.during = func(j model.RunnerClaimedJob) fate {
					if j.Kind == at {
						once.Do(func() { close(reached) })
					}
					return answers
				}
				// What the runner did last is in the queue when the server goes.
				stop := r.start()
				_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
				r.must(err)
				<-reached
				stop()
				r.during = nil
			} else {
				_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
				r.must(err)
			}
			_ = r.st.Close()
			st, err := store.Open(t.Context(), r.db)
			r.must(err)
			t.Cleanup(func() { _ = st.Close() })
			r.st = st
			m = r.manager()
			_, err = st.FailRunningAgentJobs(t.Context(), "restarted")
			r.must(err)
			r.must(m.ResumeWork(t.Context()))
			r.start()
			r.wantStarted(h)
		})
	}
}

func TestRemoteStartThatFailsWhileTheRunnerGoes(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	h.silent = true
	m.cfg.StartWait = 300 * time.Millisecond
	r.start()
	_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	eventually(t, "start failed", func() bool { s, _ := r.startJob(); return s == model.AgentJobFailed })
	if _, e := r.startJob(); !strings.Contains(e, "did not start within") {
		t.Fatalf("error = %q", e)
	}
	a := r.task().AgentSessions[0]
	if a.State != model.AgentFailed || isDir(a.WorktreePath) || h.running() != 0 {
		t.Fatalf("session %s, worktree left %v, %d hosts", a.State, isDir(a.WorktreePath), h.running())
	}
}

func TestRemoteCleanupWaitsForItsRunner(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	stop := r.start()
	_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	r.wantStarted(h)
	stop()
	r.longGone()
	a := r.task().AgentSessions[0]
	m.removeRemote(t.Context(), model.RunnerCleanup{RunnerID: a.RunnerID, ProjectID: a.ProjectID, SessionID: a.ID,
		RepoPath: r.repo, WorktreePath: a.WorktreePath, Branch: a.Branch, Step: model.CleanupForce})
	open, err := r.st.OpenRunnerCleanups(t.Context())
	r.must(err)
	if len(open) != 1 || !isDir(a.WorktreePath) {
		t.Fatalf("%d open, worktree there %v", len(open), isDir(a.WorktreePath))
	}
	r.start()
	m.CleanRunners(t.Context())
	if open, err = r.st.OpenRunnerCleanups(t.Context()); err != nil || len(open) != 0 {
		t.Fatalf("open = %+v, %v", open, err)
	}
	if isDir(a.WorktreePath) || h.running() != 0 {
		t.Fatalf("worktree there %v, %d hosts", isDir(a.WorktreePath), h.running())
	}
}

func TestRemoteChat(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	if _, err := m.StartChat(t.Context(), "test", "RUN", ChatInput{Prompt: "why"}); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("a chat without a runner: %v", err)
	}
	r.start()
	a, err := m.StartChat(t.Context(), "test", "RUN", ChatInput{Prompt: "why"})
	r.must(err)
	if a.RunnerID != r.runnerID || a.RunnerRepoPath != r.repo || a.HostPID != 0 || h.running() != 1 {
		t.Fatalf("chat = %+v, %d hosts", a, h.running())
	}
}

// longGone makes the stopped runner count as offline without the wait for it.
func (r *remoteRig) longGone() {
	r.Helper()
	_, err := r.st.DB().ExecContext(r.Context(), `UPDATE runners SET last_seen_at = '2026-01-01T00:00:00.000Z'`)
	r.must(err)
}
