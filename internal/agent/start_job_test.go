package agent_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// gatedEnv is a start environment whose host spawner waits for gate to be
// closed, so a test can look at the session while the start is in flight.
func gatedEnv(t *testing.T, gate chan struct{}) *startEnv {
	t.Helper()
	return newStartEnv(t, 10*time.Second, nil, func(u func() string) agent.Spawner {
		inner := hostSpawner(t)(u)
		return func(sid string) (agent.HostProcess, error) {
			<-gate
			return inner(sid)
		}
	})
}

func startAsync(t *testing.T, e *startEnv, in agent.StartInput) (*agent.StartAccepted, error) {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	return e.m.StartAsync(t.Context(), "tester", id, in)
}

func (e *startEnv) job(t *testing.T, id string) *model.AgentJob {
	t.Helper()
	j, err := e.st.GetAgentJob(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func (e *startEnv) comments(t *testing.T) []string {
	t.Helper()
	id, _ := model.ParseDisplayID("MOD-1")
	d, err := e.st.GetTask(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, c := range d.Comments {
		out = append(out, c.Body)
	}
	return out
}

func TestStartAsyncReturnsBeforeHostIsUp(t *testing.T) {
	gate := make(chan struct{})
	e := gatedEnv(t, gate)
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if acc.Session.State != model.AgentStarting || acc.Session.WorktreePath != "" {
		t.Errorf("session = %+v", acc.Session)
	}
	if acc.Job.State != model.AgentJobRunning || acc.Job.Kind != model.AgentJobStart || acc.Job.SessionID != acc.Session.ID {
		t.Errorf("job = %+v", acc.Job)
	}
	close(gate)
	waitFor(t, "job succeeded", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobSucceeded })
	s, err := e.st.GetAgentSession(t.Context(), acc.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.WorktreePath == "" || s.Branch == "" || s.BaseCommit == "" {
		t.Errorf("session = %+v", s)
	}
	want := "Started agent session `" + s.ID + "` (default / default / default), worktree `" + s.WorktreePath + "`, branch `" + s.Branch + "`."
	if got := e.comments(t); len(got) != 1 || got[0] != want {
		t.Errorf("comments = %q, want %q", got, want)
	}
}

func TestStartAsyncLocksTask(t *testing.T) {
	gate := make(chan struct{})
	e := gatedEnv(t, gate)
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "one"})
	if err != nil {
		t.Fatal(err)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := startAsync(t, e, agent.StartInput{Prompt: "two"}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second StartAsync = %v", err)
	}
	if _, err := e.m.StartFinish(t.Context(), "tester", id, nil, "", ""); !errors.Is(err, store.ErrConflict) {
		t.Errorf("StartFinish = %v", err)
	}
	if _, err := startTask(t, e, agent.StartInput{Prompt: "three"}); !errors.Is(err, store.ErrConflict) {
		t.Errorf("Start = %v", err)
	}
	close(gate)
	waitFor(t, "job succeeded", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobSucceeded })
}

func TestStartAsyncChecksBeforeAnyRow(t *testing.T) {
	e := newStartEnvWithHosts(t, time.Second)
	for name, in := range map[string]agent.StartInput{
		"blank prompt": {Prompt: " "},
		"bad mode":     {Prompt: "x", PermissionMode: "yolo"},
	} {
		if _, err := startAsync(t, e, in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%s: StartAsync = %v, want ErrInvalid", name, err)
		}
	}
	missing, _ := model.ParseDisplayID("MOD-99")
	if _, err := e.m.StartAsync(t.Context(), "tester", missing, agent.StartInput{Prompt: "x"}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown task = %v, want ErrNotFound", err)
	}
	jobs, err := e.st.ListAgentJobs(t.Context(), model.AgentJobFilter{})
	if err != nil || len(jobs) != 0 {
		t.Errorf("jobs = %+v, %v", jobs, err)
	}
	sessions, err := e.st.ListAgentSessions(t.Context(), taskID(t, e))
	if err != nil || len(sessions) != 0 {
		t.Errorf("sessions = %+v, %v", sessions, err)
	}
}

func TestStartAsyncWorktreeFailure(t *testing.T) {
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.Worktrees.Git = func(context.Context, string, ...string) (string, error) { return "", fmt.Errorf("no git today") }
	}, hostSpawner(t))
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobFailed })
	j := e.job(t, acc.Job.ID)
	if !strings.HasPrefix(j.Error, "create worktree: ") {
		t.Errorf("job error = %q", j.Error)
	}
	s, err := e.st.GetAgentSession(t.Context(), acc.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != model.AgentFailed || s.StateDetail != j.Error || s.WorktreePath != "" {
		t.Errorf("session = %+v, job error %q", s, j.Error)
	}
	if got := e.comments(t); len(got) != 1 || got[0] != "Start failed: "+j.Error {
		t.Errorf("comments = %q", got)
	}
	// The lock is released after the job row is completed, so allow a moment.
	var again *agent.StartAccepted
	waitFor(t, "lock released", func() bool {
		again, err = startAsync(t, e, agent.StartInput{Prompt: "again"})
		return !errors.Is(err, store.ErrConflict)
	})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "second job failed", func() bool { return e.job(t, again.Job.ID).State == model.AgentJobFailed })
}

func TestStartAsyncHostFailure(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "STUB-FAIL please"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobFailed })
	j := e.job(t, acc.Job.ID)
	s, err := e.st.GetAgentSession(t.Context(), acc.Session.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != model.AgentFailed || j.Error == "" {
		t.Errorf("session = %+v, job = %+v", s, j)
	}
	if s.WorktreePath == "" {
		t.Error("the worktree was never recorded")
	}
	if _, err := os.Stat(s.WorktreePath); !os.IsNotExist(err) {
		t.Errorf("worktree %s remains: %v", s.WorktreePath, err)
	}
	if got := e.comments(t); len(got) != 1 || !strings.HasPrefix(got[0], "Start failed: ") {
		t.Errorf("comments = %q", got)
	}
}

// gatedWorktreeEnv holds the first git call of the worktree creation until gate
// is closed and then runs the real git, so a test can look at the session
// while its worktree fields are certainly still empty. entered is closed when
// the first call is waiting.
func gatedWorktreeEnv(t *testing.T, gate, entered chan struct{}) *startEnv {
	t.Helper()
	var once sync.Once
	return newStartEnv(t, 10*time.Second, func(c *agent.ManagerConfig) {
		// The restart grace is over, so the sweep judges the host by its silence.
		c.StartedAt = time.Now().Add(-time.Hour)
		c.Worktrees.Git = func(ctx context.Context, dir string, args ...string) (string, error) {
			once.Do(func() { close(entered) })
			<-gate
			out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
			return string(out), err
		}
	}, hostSpawner(t))
}

func TestSweepSparesSessionWhoseWorktreeIsBeingMade(t *testing.T) {
	gate, entered := make(chan struct{}), make(chan struct{})
	e := gatedWorktreeEnv(t, gate, entered)
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	// Make the session look as if it had waited for a host for minutes.
	old := time.Now().Add(-10 * time.Minute)
	if err := e.st.UpdateAgentSession(t.Context(), acc.Session.ID, model.AgentSessionUpdate{HostSeenAt: &old}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Sweep(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := e.state(t, acc.Session.ID); got != model.AgentStarting {
		t.Errorf("state = %s, want starting", got)
	}
	close(gate)
	waitFor(t, "job succeeded", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobSucceeded })
}

func TestStartAsyncInitTimeout(t *testing.T) {
	// A host that never reports claude's system/init.
	e := newStartEnv(t, 100*time.Millisecond, nil, func(func() string) agent.Spawner {
		return func(string) (agent.HostProcess, error) { return agent.HostProcess{}, nil }
	})
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "job failed", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobFailed })
	j := e.job(t, acc.Job.ID)
	if !strings.HasPrefix(j.Error, "claude did not start within 100ms") {
		t.Errorf("job error = %q", j.Error)
	}
	if got := e.state(t, acc.Session.ID); got != model.AgentFailed {
		t.Errorf("session state = %s, want failed", got)
	}
	if got := e.comments(t); len(got) != 1 || got[0] != "Start failed: "+j.Error {
		t.Errorf("comments = %q", got)
	}
}

func TestSessionWithoutWorktreeIsReadable(t *testing.T) {
	gate, entered := make(chan struct{}), make(chan struct{})
	e := gatedWorktreeEnv(t, gate, entered)
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	<-entered
	// The worktree is being made, so its fields are certainly empty.
	s, err := e.m.Session(t.Context(), acc.Session.ID)
	if err != nil {
		t.Errorf("Session: %v", err)
	} else if s.WorktreePath != "" {
		t.Errorf("worktree_path = %q, want empty", s.WorktreePath)
	}
	id, _ := model.ParseDisplayID("MOD-1")
	if _, err := e.st.GetTask(t.Context(), id); err != nil {
		t.Errorf("GetTask: %v", err)
	}
	if _, err := e.m.Changes(t.Context(), acc.Session.ID); err != nil {
		t.Errorf("Changes: %v", err)
	}
	if _, err := e.m.FinishCandidates(t.Context(), id); err != nil {
		t.Errorf("FinishCandidates: %v", err)
	}
	close(gate)
	waitFor(t, "job succeeded", func() bool { return e.job(t, acc.Job.ID).State == model.AgentJobSucceeded })
}

func (e *startEnv) api(t *testing.T, method, path string, body any) (int, map[string]any) {
	t.Helper()
	var rd *strings.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = strings.NewReader(string(b))
	} else {
		rd = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Authorization", "Bearer "+testToken)
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	e.handler.ServeHTTP(rec, req)
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return rec.Code, out
}

func TestStartEndpointAnswers202(t *testing.T) {
	gate := make(chan struct{})
	e := gatedEnv(t, gate)
	status, out := e.api(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", map[string]any{"prompt": "hello"})
	if status != http.StatusAccepted {
		t.Fatalf("status = %d %v", status, out)
	}
	sess, _ := out["session"].(map[string]any)
	job, _ := out["job"].(map[string]any)
	if sess["state"] != "starting" || job["kind"] != "start" || job["session_id"] != sess["id"] {
		t.Errorf("body = %v", out)
	}
	if status, _ := e.api(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", map[string]any{"prompt": "two"}); status != http.StatusConflict {
		t.Errorf("second start = %d", status)
	}
	close(gate)
	jobID, _ := job["id"].(string)
	waitFor(t, "job succeeded", func() bool { return e.job(t, jobID).State == model.AgentJobSucceeded })
}

func TestStartEndpointFailureArrivesInJob(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	status, out := e.api(t, http.MethodPost, "/api/v1/tasks/MOD-1/agent-sessions", map[string]any{"prompt": "STUB-FAIL please"})
	if status != http.StatusAccepted {
		t.Fatalf("status = %d %v", status, out)
	}
	jobID, _ := out["job"].(map[string]any)["id"].(string)
	waitFor(t, "job failed", func() bool { return e.job(t, jobID).State == model.AgentJobFailed })
	status, got := e.api(t, http.MethodGet, "/api/v1/agent-jobs/"+jobID, nil)
	if status != http.StatusOK || got["error"] == "" {
		t.Errorf("job = %d %v", status, got)
	}
}

func TestStartAsyncFailureWakesSessionSubscribers(t *testing.T) {
	release := make(chan struct{})
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) {
		c.Worktrees.Git = func(context.Context, string, ...string) (string, error) {
			<-release
			return "", fmt.Errorf("no git today")
		}
	}, hostSpawner(t))
	acc, err := startAsync(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	// An open Agent tab streams the session: the failure has to wake it.
	wake, unsub := e.m.Subscribe(acc.Session.ID)
	defer unsub()
	close(release)
	select {
	case <-wake:
	case <-time.After(5 * time.Second):
		t.Fatal("the failed start did not notify the session's subscribers")
	}
}
