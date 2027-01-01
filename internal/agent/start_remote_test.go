package agent

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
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
		"stop":      func(_ *remoteRig, m *Manager, sid string) { m.Stop(sid) },
		"stop host": func(r *remoteRig, m *Manager, sid string) { r.must(m.StopHost(r.Context(), sid)) },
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

// The host log of a remote session stays on its runner, so what claude printed
// has to come from the exit event. The sign-in line need not be the last one.
func TestRemoteStartSignInFailureIsRetried(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	h.silent = true
	r.start()
	acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	eventually(t, "host runs", func() bool { return h.running() == 1 })
	_, err = r.st.AppendAgentEvents(t.Context(), acc.Session.ID, []model.AgentEvent{{Seq: 1, Source: "host", Type: "host/exit", CreatedAt: time.Now(),
		Payload: []byte(`{"code":1,"message":"claude exited with code 1: bye","stderr":["Not logged in · Please run /login","bye"]}`)}})
	r.must(err)
	m.Notify(acc.Session.ID)
	eventually(t, "start failed", func() bool { s, _ := r.startJob(); return s == model.AgentJobFailed })
	a := r.task().AgentSessions[0]
	if a.State != model.AgentFailed || a.ResumeKind != model.ResumeKindSignIn || a.ResumeAt == nil {
		t.Fatalf("session %s, resume %q at %v, detail %q", a.State, a.ResumeKind, a.ResumeAt, a.StateDetail)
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

// A chat about milepost belongs to no project, so the default list decides.
func TestRemoteHelpChat(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	_, err := r.st.SetDefaultRunners(t.Context(), "test", []string{"studio"})
	r.must(err)
	in := ChatInput{Prompt: "How do I set the port?"}
	if _, err := m.StartHelpChat(t.Context(), "test", in); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("a chat without a runner: %v", err)
	}
	stop := r.start()
	a, err := m.StartHelpChat(t.Context(), "test", in)
	r.must(err)
	if !a.Help || a.RunnerID != r.runnerID || h.running() != 1 {
		t.Fatalf("chat = %+v, %d hosts", a, h.running())
	}
	// The host makes the directory on its own machine.
	info, err := m.HostInfo(t.Context(), a.ID)
	r.must(err)
	if info.Worktree != "" || !info.ReadOnly {
		t.Fatalf("host info = %+v", info)
	}

	stopped := model.AgentStopped
	zero := 0
	r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped, HostPID: &zero}))
	a, err = r.st.GetAgentSession(t.Context(), a.ID)
	r.must(err)
	r.must(m.resume(t.Context(), a, false))
	eventually(t, "a second host", func() bool { return r.count(model.RunnerJobSessionLaunch) == 2 })
	r.away(stop)
}

// A project without a runner list and without a repository, such as the inbox,
// has nothing that ties its chats to the server, so the default list decides.
func TestRemoteChatWithoutARepository(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	_, err := r.st.SetDefaultRunners(t.Context(), "test", []string{"studio"})
	r.must(err)
	_, err = r.st.CreateProject(t.Context(), "test", model.CreateProjectInput{Prefix: "INB", Name: "Inbox"})
	r.must(err)
	in := ChatInput{Prompt: "an idea"}
	if _, err := m.StartChat(t.Context(), "test", "INB", in); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("a chat without a runner: %v", err)
	}
	stop := r.start()
	a, err := m.StartChat(t.Context(), "test", "INB", in)
	r.must(err)
	if a.RunnerID != r.runnerID || a.RunnerRepoPath != "" || h.running() != 1 {
		t.Fatalf("chat = %+v, %d hosts", a, h.running())
	}
	// The host makes the directory on its own machine, and the chat is told
	// that it has no repository.
	info, err := m.HostInfo(t.Context(), a.ID)
	r.must(err)
	p, err := r.st.GetProject(t.Context(), "INB")
	r.must(err)
	if info.Worktree != "" || !info.ReadOnly || !strings.HasPrefix(info.AppendSystemPrompt, strings.TrimRight(RepolessChatSystemPrompt(p, "", nil, ""), "\n")) {
		t.Fatalf("host info = %+v", info)
	}

	stopped := model.AgentStopped
	zero := 0
	r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &stopped, HostPID: &zero}))
	a, err = r.st.GetAgentSession(t.Context(), a.ID)
	r.must(err)
	r.must(m.resume(t.Context(), a, false))
	eventually(t, "a second host", func() bool { return r.count(model.RunnerJobSessionLaunch) == 2 })
	r.away(stop)
}

// Its repository is on the server, so the default list has no say.
func TestChatOfAServerRepositoryStaysThere(t *testing.T) {
	t.Parallel()
	r, m, _ := sessionRig(t)
	_, err := r.st.SetDefaultRunners(t.Context(), "test", []string{"studio"})
	r.must(err)
	_, err = r.st.CreateProject(t.Context(), "test", model.CreateProjectInput{Prefix: "HERE", Name: "Here", RepoPath: &r.repo})
	r.must(err)
	p, err := r.st.GetProject(t.Context(), "HERE")
	r.must(err)
	id, err := m.chatRunner(t.Context(), p, model.AgentBackendClaude)
	r.must(err)
	if id != model.LocalRunnerID {
		t.Fatalf("runner = %s", id)
	}
}

// A server without claude or git still starts what goes to a runner.
func TestServerWithoutTools(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	why := ""
	m.cfg.LocalReason = func() string { return why }
	unavailable := func(want string) {
		t.Helper()
		if got := m.Unavailable(t.Context()); got != want {
			t.Fatalf("unavailable = %q, want %q", got, want)
		}
	}
	unavailable("")
	why = "claude not found"
	unavailable("")
	r.start()
	_, err := m.Start(t.Context(), "test", run1(), StartInput{Prompt: "go"})
	r.must(err)
	r.wantStarted(h)

	// Without a runner the same project belongs to the server.
	_, err = r.st.UpdateProject(t.Context(), "test", "RUN", model.UpdateProjectInput{RepoPath: &r.repo})
	r.must(err)
	_, err = r.st.SetProjectRunners(t.Context(), "test", "RUN", nil)
	r.must(err)
	unavailable(why)
	if pl, err := m.StartPlace(t.Context(), run1(), model.AgentBackendClaude); err != nil || pl.Remote || pl.Away != why {
		t.Fatalf("place = %+v, %v", pl, err)
	}
	if _, err := m.StartChat(t.Context(), "test", "RUN", ChatInput{Prompt: "why"}); !errors.Is(err, store.ErrUnavailable) || !strings.Contains(err.Error(), why) {
		t.Fatalf("chat on the server: %v", err)
	}
	if _, err := m.StartHelpChat(t.Context(), "test", ChatInput{Prompt: "why"}); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("help chat on the server: %v", err)
	}
	m.cfg.RemoteSessions = false
	unavailable(why)
}

// addRunner adds a runner that has never connected to the project's list.
func (r *remoteRig) addRunner(name, path string, first bool) {
	r.Helper()
	en, err := r.st.AddRunner(r.Context(), name)
	r.must(err)
	_, err = r.st.RegisterRunner(r.Context(), en.Code)
	r.must(err)
	list := []model.ProjectRunnerInput{{Runner: "studio", RepoPath: r.repo}, {Runner: name, RepoPath: path}}
	if first {
		slices.Reverse(list)
	}
	_, err = r.st.SetProjectRunners(r.Context(), "test", "RUN", list)
	r.must(err)
}

func TestRemoteStartOnAChosenRunner(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	r.addRunner("attic", "/attic", false)
	r.start()
	_, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Runner: "cellar"})
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("a runner outside the list: %v", err)
	}
	acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Runner: "attic"})
	r.must(err)
	eventually(t, "the job for attic", func() bool {
		jobs, err := r.st.ListRunnerJobs(t.Context(), model.RunnerJobWaiting, "attic")
		r.must(err)
		return len(jobs) == 1
	})
	a, err := m.Session(t.Context(), acc.Session.ID)
	r.must(err)
	if w := a.RunnerWait; a.Runner != "" || w == nil || w.Runner != "attic" || w.Status != model.RunnerNotConnected {
		t.Fatalf("session on %q waits for %+v", a.Runner, w)
	}
	// studio is there, and still leaves it alone.
	if n := r.count(model.RunnerJobWorktreeCreate); n != 0 {
		t.Fatalf("studio made %d worktrees", n)
	}

	// The choice outlives the server.
	jobs, err := r.st.PlannedAgentJobs(t.Context())
	r.must(err)
	var plan startPlan
	r.must(json.Unmarshal(jobs[0].Plan, &plan))
	if plan.Runner == "" || plan.Runner == r.runnerID {
		t.Fatalf("the plan names runner %q", plan.Runner)
	}
	m.Stop(acc.Session.ID)
	r.wantNothing(h)
}

func TestRemoteStartOnTheSecondRunner(t *testing.T) {
	t.Parallel()
	r, m, h := sessionRig(t)
	r.addRunner("attic", "/attic", true)
	acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Runner: "studio"})
	r.must(err)
	r.start()
	r.wantStarted(h)

	preview := "https://studio.example.ts.net/x/"
	a, err := m.Session(t.Context(), acc.Session.ID)
	r.must(err)
	if a.Runner != "studio" || a.RunnerWait != nil || a.PreviewURL != nil {
		t.Fatalf("session = %+v", a)
	}
	_, err = r.st.HeartbeatRunner(t.Context(), r.runnerID, model.RunnerHeartbeat{InstanceID: r.instance, Protocol: model.RunnerProtocol,
		Previews: []model.RunnerPreview{{Worktree: a.WorktreePath, URL: preview}}})
	r.must(err)
	a, err = m.Session(t.Context(), a.ID)
	r.must(err)
	if a.PreviewURL == nil || *a.PreviewURL != preview {
		t.Fatalf("preview = %v", a.PreviewURL)
	}
}

func TestRestartKeepsTheChosenRunner(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct{ named, want string }{
		"chosen":     {"attic", "attic"},
		"other case": {"ATTIC", "attic"},
		"not chosen": {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, _ := sessionRig(t)
			r.addRunner("attic", "/attic", false)
			r.restart(t.Context())
			acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Runner: c.named})
			r.must(err)
			in, err := r.st.AgentRestartInput(t.Context(), acc.Session.ID)
			r.must(err)
			if in.Runner != c.want {
				t.Fatalf("restart on %q, want %q", in.Runner, c.want)
			}
			// studio is there and attic is not.
			restart := model.AgentResumeCandidate{SessionID: acc.Session.ID, Task: run1(), Restart: true}
			if got := m.ResumePlace(t.Context(), restart).Away != ""; got != (c.want != "") {
				t.Fatalf("the restart waits: %v", got)
			}
			m.Stop(acc.Session.ID)
		})
	}
}

// A chosen runner that can no longer be used is not replaced by another one.
// The restart does not wait for it either: it fails and says why.
func TestRestartWithoutTheChosenRunner(t *testing.T) {
	t.Parallel()
	for name, drop := range map[string]func(r *remoteRig){
		"revoked": func(r *remoteRig) {
			_, err := r.st.RevokeRunner(r.Context(), "attic")
			r.must(err)
		},
		"off the list": func(r *remoteRig) {
			_, err := r.st.SetProjectRunners(r.Context(), "test", "RUN", []model.ProjectRunnerInput{{Runner: "studio", RepoPath: r.repo}})
			r.must(err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, _ := sessionRig(t)
			r.addRunner("attic", "/attic", false)
			r.restart(t.Context())
			acc, err := m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: "go", Runner: "attic"})
			r.must(err)
			drop(r)
			restart := model.AgentResumeCandidate{SessionID: acc.Session.ID, Task: run1(), Restart: true}
			if m.ResumePlace(t.Context(), restart).Away != "" {
				t.Fatal("the restart waits for a runner that cannot be used")
			}
			in, err := r.st.AgentRestartInput(t.Context(), acc.Session.ID)
			r.must(err)
			_, err = m.StartAsync(t.Context(), "test", run1(), StartInput{Prompt: in.Prompt, Runner: in.Runner})
			if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), "runner attic is not in the runner list") {
				t.Fatalf("restart: %v", err)
			}
			m.Stop(acc.Session.ID)
		})
	}
}
