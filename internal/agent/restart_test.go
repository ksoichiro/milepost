package agent_test

import (
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// countingSpawner is hostSpawner that counts the hosts it starts.
func countingSpawner(t *testing.T, spawned *atomic.Int32) func(serverURL func() string) agent.Spawner {
	return func(u func() string) agent.Spawner {
		inner := hostSpawner(t)(u)
		return func(sid string) (agent.HostProcess, error) { spawned.Add(1); return inner(sid) }
	}
}

// startIdle starts a task session and waits until its first turn ended.
func startIdle(t *testing.T, e *startEnv) *model.AgentSession {
	t.Helper()
	a, err := startTask(t, e, agent.StartInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	return a
}

func TestRestartIdleSessionResumesWithNewHost(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startIdle(t, e)
	spawned.Store(0)

	if err := e.m.Restart(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
	// The old host exited and the new one was started to resume the conversation.
	waitFor(t, "host/exit then a resuming host/start", func() bool {
		evs, _ := e.st.AgentEvents(t.Context(), a.ID, 0, 0)
		exited, resumed := false, 0
		for _, ev := range evs {
			switch {
			case ev.Type == "host/exit":
				exited = true
			case ev.Type == "host/start" && exited && strings.Contains(string(ev.Payload), "--resume"):
				resumed++
			}
		}
		return resumed == 1
	})
	waitFor(t, "idle after restart without a message", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	// A message right after the restart reaches the new host.
	if err := e.m.Send(t.Context(), a.ID, "after restart", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
}

func TestRestartNeedsIdle(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	spawned.Store(0)
	if err := e.m.Restart(t.Context(), a.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Restart of a running session = %v, want ErrConflict", err)
	}
	if n := spawned.Load(); n != 0 {
		t.Errorf("spawned %d hosts", n)
	}
}

func TestRestartRefusesSessionWithoutHost(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startStopped(t, e)
	spawned.Store(0)
	if err := e.m.Restart(t.Context(), a.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("Restart of a stopped session = %v, want ErrConflict", err)
	}
	if n := spawned.Load(); n != 0 {
		t.Errorf("spawned %d hosts", n)
	}
}

func TestRestartUnknownSession(t *testing.T) {
	e := newStartEnvWithHosts(t, time.Second)
	if err := e.m.Restart(t.Context(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("Restart = %v, want ErrNotFound", err)
	}
}

// A host that does not exit after the stop must not get a second host beside it.
func TestRestartSpawnsNothingWhenHostWillNotStop(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, time.Second, func(c *agent.ManagerConfig) { c.StopGrace = 50 * time.Millisecond },
		func(func() string) agent.Spawner {
			return func(string) (agent.HostProcess, error) { spawned.Add(1); return agent.HostProcess{}, nil }
		})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	// An idle session whose host keeps polling (seen just now) and ignores stop.
	state, seen := model.AgentIdle, time.Now()
	if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &state, HostSeenAt: &seen}); err != nil {
		t.Fatal(err)
	}
	if err := e.m.Restart(ctx, a.ID); err == nil {
		t.Fatal("Restart = nil, want an error")
	}
	if n := spawned.Load(); n != 0 {
		t.Errorf("spawned %d hosts beside a live one", n)
	}
	if got := e.state(t, a.ID); got != model.AgentIdle {
		t.Errorf("state = %s, want idle", got)
	}
}

func TestConcurrentRestartsSpawnOneHost(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startIdle(t, e)
	spawned.Store(0)
	errs := make(chan error, 2)
	for range 2 {
		go func() { errs <- e.m.Restart(t.Context(), a.ID) }()
	}
	var ok, conflict int
	for range 2 {
		switch err := <-errs; {
		case err == nil:
			ok++
		case errors.Is(err, store.ErrConflict):
			conflict++
		default:
			t.Errorf("Restart = %v", err)
		}
	}
	if ok != 1 || conflict != 1 || spawned.Load() != 1 {
		t.Errorf("ok = %d, conflict = %d, spawned = %d; want 1, 1, 1", ok, conflict, spawned.Load())
	}
}

func TestRestartClearsPendingResume(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-LIMIT"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	waitFor(t, "resume_at", func() bool {
		got, _ := e.st.GetAgentSession(t.Context(), a.ID)
		return got.ResumeAt != nil
	})
	if err := e.m.Restart(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.st.GetAgentSession(t.Context(), a.ID); got.ResumeAt != nil {
		t.Errorf("resume_at = %v after Restart, want nil", got.ResumeAt)
	}
}

func TestRestartChat(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a, err := e.m.StartChat(t.Context(), "tester", "MOD", agent.ChatInput{Prompt: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "idle", func() bool { return e.state(t, a.ID) == model.AgentIdle })
	spawned.Store(0)
	if err := e.m.Restart(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
	if err := e.m.Send(t.Context(), a.ID, "again", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "resumed reply", func() bool { return e.hasEvent(t, a.ID, "Resumed "+a.ConversationID) })
}

func TestRestartAfterTurnWaitsForIdle(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a, err := startTask(t, e, agent.StartInput{Prompt: "STUB-SLOW"})
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "running", func() bool { return e.state(t, a.ID) == model.AgentRunning })
	spawned.Store(0)
	// Asking twice schedules one restart.
	for range 2 {
		if err := e.m.RestartAfterTurn(t.Context(), a.ID); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(200 * time.Millisecond)
	if n := spawned.Load(); n != 0 {
		t.Fatalf("spawned %d hosts while the turn was running", n)
	}
	// The turn ends: the session goes idle and then restarts.
	if err := e.m.Interrupt(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "restart", func() bool { return spawned.Load() == 1 })
	time.Sleep(300 * time.Millisecond)
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
}

func TestRestartAfterTurnRestartsIdleSessionAtOnce(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, 10*time.Second, nil, countingSpawner(t, &spawned))
	a := startIdle(t, e)
	spawned.Store(0)
	if err := e.m.RestartAfterTurn(t.Context(), a.ID); err != nil {
		t.Fatal(err)
	}
	if n := spawned.Load(); n != 1 {
		t.Errorf("spawned %d hosts, want 1", n)
	}
}

func TestRestartAfterTurnDropsSessionThatFailed(t *testing.T) {
	var spawned atomic.Int32
	e := newStartEnv(t, time.Second, nil, func(func() string) agent.Spawner {
		return func(string) (agent.HostProcess, error) { spawned.Add(1); return agent.HostProcess{}, nil }
	})
	ctx := t.Context()
	id, _ := model.ParseDisplayID("MOD-1")
	a, err := e.st.CreateAgentSession(ctx, "tester", id, model.NewAgentSession{
		ConversationID: newUUID("MOD-1"), WorktreePath: e.repo, Branch: "b", Prompt: "p"})
	if err != nil {
		t.Fatal(err)
	}
	set := func(s model.AgentState) {
		seen := time.Now()
		if err := e.st.UpdateAgentSession(ctx, a.ID, model.AgentSessionUpdate{State: &s, HostSeenAt: &seen}); err != nil {
			t.Fatal(err)
		}
	}
	set(model.AgentRunning)
	if err := e.m.RestartAfterTurn(ctx, a.ID); err != nil {
		t.Fatal(err)
	}
	set(model.AgentFailed)
	if _, err := e.m.AppendEvents(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	// Back to idle later (for example by a resume): the dropped request stays dropped.
	set(model.AgentIdle)
	if _, err := e.m.AppendEvents(ctx, a.ID, nil); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if n := spawned.Load(); n != 0 {
		t.Errorf("spawned %d hosts", n)
	}
}

func TestRestartAfterTurnRejectsSessionWithoutHost(t *testing.T) {
	e := newStartEnvWithHosts(t, 10*time.Second)
	a := startStopped(t, e)
	if err := e.m.RestartAfterTurn(t.Context(), a.ID); !errors.Is(err, store.ErrConflict) {
		t.Fatalf("RestartAfterTurn = %v, want ErrConflict", err)
	}
	if err := e.m.RestartAfterTurn(t.Context(), "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("RestartAfterTurn of an unknown session = %v, want ErrNotFound", err)
	}
}
