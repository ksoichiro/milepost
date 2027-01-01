package store

import (
	"errors"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

func intPtr(n int) *int { return &n }

func (e *runnerEnv) limit(name string, n int) *model.Runner {
	e.Helper()
	r, err := e.s.UpdateRunner(e.ctx, name, model.UpdateRunnerInput{MaxSessions: &n})
	e.must(err)
	return r
}

// start creates a task and a session for it.
func (e *runnerEnv) start(in model.NewAgentSession) (string, error) {
	e.Helper()
	task, err := e.s.CreateTask(e.ctx, "test", "RUN", model.CreateTaskInput{Title: "work"})
	e.must(err)
	id, err := model.ParseDisplayID(task.DisplayID)
	e.must(err)
	in.ConversationID, in.PermissionMode = "c-"+task.DisplayID, "auto"
	a, err := e.s.CreateAgentSession(e.ctx, "test", id, in)
	if err != nil {
		return "", err
	}
	return a.ID, nil
}

func (e *runnerEnv) state(session string, state model.AgentState) {
	e.Helper()
	e.must(e.s.UpdateAgentSession(e.ctx, session, model.AgentSessionUpdate{State: &state}))
}

func (e *runnerEnv) wantSlots(id string, working, max int) {
	e.Helper()
	slots, err := e.s.RunnerSlots(e.ctx)
	e.must(err)
	if got := slots[id]; got.Working != working || got.Max != max {
		e.Fatalf("slots of %s = %+v, want %d of %d", id, got, working, max)
	}
	runners, err := e.s.ListRunners(e.ctx)
	e.must(err)
	for _, r := range runners {
		if r.ID == id && (r.WorkingSessions != working || r.MaxSessions != max) {
			e.Fatalf("runner %s = %d of %d, want %d of %d", r.Name, r.WorkingSessions, r.MaxSessions, working, max)
		}
	}
}

func TestRunnerLimitIsStored(t *testing.T) {
	e := newRunnerEnv(t)
	studio := e.online("studio")
	e.wantSlots(studio, 0, 0)
	if r := e.limit("studio", 2); r.MaxSessions != 2 || r.Name != "studio" || !r.Enabled {
		t.Fatalf("update = %+v", r)
	}
	e.limit(model.LocalRunnerID, 1)
	e.wantSlots(studio, 0, 2)
	e.wantSlots(model.LocalRunnerID, 0, 1)
	e.beat(studio)
	e.wantSlots(studio, 0, 2)
	e.limit("studio", 0)
	e.wantSlots(studio, 0, 0)
	for _, n := range []int{-1, model.MaxRunnerSessions + 1} {
		_, err := e.s.UpdateRunner(e.ctx, "studio", model.UpdateRunnerInput{MaxSessions: intPtr(n)})
		e.wantErr(err, ErrInvalid, "max_sessions")
	}
}

func TestRunnerSlotsCountWorkingTaskSessions(t *testing.T) {
	e := newRunnerEnv(t)
	studio, air := e.online("studio"), e.online("air")
	local := e.session()
	e.wantSlots(model.LocalRunnerID, 1, 0)

	waiting, err := e.start(model.NewAgentSession{WaitsForRunner: true, PlannedRunnerID: studio})
	e.must(err)
	e.wantSlots(studio, 1, 0)
	// Another runner took it: it counts there and no longer where it was planned.
	if _, err := e.s.db.Exec(`UPDATE agent_sessions SET runner_id = ? WHERE id = ?`, air, waiting); err != nil {
		t.Fatal(err)
	}
	e.wantSlots(studio, 0, 0)
	e.wantSlots(air, 1, 0)

	e.state(local, model.AgentRunning)
	e.wantSlots(model.LocalRunnerID, 1, 0)
	e.state(local, model.AgentIdle)
	e.wantSlots(model.LocalRunnerID, 0, 0)
	if _, err := e.s.CreateAgentChat(e.ctx, "test", "RUN", model.NewAgentChat{ConversationID: "chat", Prompt: "hello"}); err != nil {
		t.Fatal(err)
	}
	e.wantSlots(model.LocalRunnerID, 0, 0)
}

func TestAutomaticStartKeepsToTheRunnerLimit(t *testing.T) {
	e := newRunnerEnv(t)
	studio := e.online("studio")
	auto := model.NewAgentSession{WithinRunnerLimit: true}
	onStudio := model.NewAgentSession{WithinRunnerLimit: true, WaitsForRunner: true, PlannedRunnerID: studio}
	for range 2 {
		_, err := e.start(auto)
		e.must(err)
	}
	e.limit(model.LocalRunnerID, 2)
	e.limit("studio", 1)

	_, err := e.start(auto)
	e.wantErr(err, ErrRunnerFull, "2 of 2")
	if errors.Is(err, ErrConflict) {
		t.Fatal("a full runner looks like a conflict")
	}
	_, err = e.start(onStudio)
	e.must(err)
	_, err = e.start(onStudio)
	e.wantErr(err, ErrRunnerFull, "studio")

	// The owner may go over the limit.
	_, err = e.start(model.NewAgentSession{})
	e.must(err)
	e.wantSlots(model.LocalRunnerID, 3, 2)
}

func TestRefusedStartKeepsAnEarlierResume(t *testing.T) {
	e := newRunnerEnv(t)
	old := e.session()
	e.state(old, model.AgentStopped)
	putResume(t, e.s, old, time.Now(), 1)
	e.session()
	e.limit(model.LocalRunnerID, 1)
	_, err := e.s.CreateAgentSession(e.ctx, "test", model.DisplayID{Prefix: "RUN", Number: 1}, model.NewAgentSession{ConversationID: "again", PermissionMode: "auto", WithinRunnerLimit: true})
	e.wantErr(err, ErrRunnerFull, "local")
	if at, n := rawResume(t, e.s, old); at == "" || n != 1 {
		t.Fatalf("resume = %q, %d", at, n)
	}
}

func TestTakeAgentResumeWaitsForTheRunner(t *testing.T) {
	e := newRunnerEnv(t)
	now := time.Now()
	due, busy := e.session(), e.session()
	e.state(due, model.AgentIdle)
	putResume(t, e.s, due, now.Add(-time.Minute), 1)
	e.limit(model.LocalRunnerID, 1)

	take := func(want ResumeOutcome) {
		t.Helper()
		if got, err := e.s.TakeAgentResume(e.ctx, due, now, 3); err != nil || got != want {
			t.Fatalf("take = %v, %v, want %v", got, err, want)
		}
	}
	take(ResumeFull)
	if at, n := rawResume(t, e.s, due); at == "" || n != 1 {
		t.Fatalf("resume = %q, %d", at, n)
	}
	e.state(busy, model.AgentIdle)
	take(ResumeSend)
}

// A restart makes a new session, which may be on another runner.
func TestTakeAgentResumeLeavesARestartToTheStart(t *testing.T) {
	e := newRunnerEnv(t)
	now := time.Now()
	failed := e.session()
	e.session()
	e.state(failed, model.AgentFailed)
	putResume(t, e.s, failed, now.Add(-time.Minute), 0)
	if _, err := e.s.db.Exec(`UPDATE agent_sessions SET resume_kind = ?, sign_in_since = ? WHERE id = ?`, model.ResumeKindSignIn, formatTime(now), failed); err != nil {
		t.Fatal(err)
	}
	e.limit(model.LocalRunnerID, 1)
	if got, err := e.s.TakeAgentResume(e.ctx, failed, now, 3); err != nil || got != ResumeSend {
		t.Fatalf("take = %v, %v", got, err)
	}
}

func TestHeartbeatLoad(t *testing.T) {
	e := newRunnerEnv(t)
	id := e.add("studio")
	load := func() *model.RunnerLoad {
		t.Helper()
		runners, err := e.s.ListRunners(e.ctx)
		e.must(err)
		return runners[1].Load
	}
	if out := e.beat(id); !out.AcceptsLoad {
		t.Fatal("the server does not say that it takes the load")
	}
	if got := load(); got != nil {
		t.Fatalf("load = %+v", got)
	}
	wake := e.s.runnerWake()
	e.beatWith(id, model.RunnerHeartbeat{InstanceID: "i-" + id, Load: &model.RunnerLoad{CPUPercent: intPtr(0), MemoryUsed: 3, MemoryTotal: 8}})
	got := load()
	if got == nil || got.CPUPercent == nil || *got.CPUPercent != 0 || got.MemoryUsed != 3 || got.MemoryTotal != 8 {
		t.Fatalf("load = %+v", got)
	}
	select {
	case <-wake:
		t.Fatal("the load woke everything that waits for a runner")
	default:
	}
	e.t = e.t.Add(time.Hour)
	if got := load(); got != nil {
		t.Fatalf("load while offline = %+v", got)
	}
	// A runner that cannot read it any more shows no old value.
	e.beat(id)
	if got := load(); got != nil {
		t.Fatalf("load = %+v", got)
	}
}
