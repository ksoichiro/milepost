package agent

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// silent makes the host of the session unheard of for long. It writes through
// the store: a direct write skips the store's write lock, and the transaction of
// a runner that works meanwhile then fails with SQLITE_BUSY_SNAPSHOT. Its job
// would never end, and neither would the test.
func (r *remoteRig) silent(id string) {
	r.Helper()
	long := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	r.must(r.st.UpdateAgentSession(r.Context(), id, model.AgentSessionUpdate{HostSeenAt: &long}))
}

// beats sends n heartbeats of the runner that name the sessions.
func (r *remoteRig) beats(n int, sessions ...string) {
	r.Helper()
	for range n {
		_, err := r.st.HeartbeatRunner(r.Context(), r.runnerID, model.RunnerHeartbeat{InstanceID: "i", Starting: true,
			Protocol: model.RunnerProtocol, Sessions: &sessions})
		r.must(err)
	}
}

// TestRemoteSessionStateFollowsTheRunner is the table of design 7.3.
func TestRemoteSessionStateFollowsTheRunner(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		state, want model.AgentState
		beats       func(r *remoteRig, id string)
	}{
		"runner offline":     {model.AgentRunning, model.AgentRunning, func(*remoteRig, string) {}},
		"host lost server":   {model.AgentRunning, model.AgentRunning, func(r *remoteRig, id string) { r.beats(3, id) }},
		"missing once":       {model.AgentRunning, model.AgentRunning, func(r *remoteRig, _ string) { r.beats(1) }},
		"missing, came back": {model.AgentRunning, model.AgentRunning, func(r *remoteRig, id string) { r.beats(1); r.beats(1, id); r.beats(1) }},
		"missing at work":    {model.AgentRunning, model.AgentFailed, func(r *remoteRig, _ string) { r.beats(2) }},
		"missing when idle":  {model.AgentIdle, model.AgentStopped, func(r *remoteRig, _ string) { r.beats(2) }},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			r, m, _, a, stop := runningSession(t, false)
			r.away(stop)
			r.silent(a.ID)
			r.must(r.st.UpdateAgentSession(t.Context(), a.ID, model.AgentSessionUpdate{State: &c.state}))
			// The server has been up for longer than a host may be silent.
			m.started = m.started.Add(-2 * hostStaleAfter)
			c.beats(r, a.ID)
			r.must(m.Sweep(t.Context()))
			if got := r.task().AgentSessions[0].State; got != c.want {
				t.Fatalf("state = %s, want %s", got, c.want)
			}
		})
	}
}

// hostOf plays the host of a session: it polls for commands and takes them. The
// returned function ends it.
func (r *remoteRig) hostOf(m *Manager, id string, take func(Command)) func() {
	ctx, cancel := context.WithCancel(r.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		for ctx.Err() == nil {
			cmds, err := m.PollCommands(ctx, id, time.Second)
			if err != nil {
				return
			}
			for _, c := range cmds {
				take(c)
				_ = m.AckCommand(ctx, id, c.ID)
			}
		}
	}()
	return func() { cancel(); <-done }
}

func (r *remoteRig) kept(m *Manager, id string) []string {
	r.Helper()
	list, err := m.Messages(r.Context(), id)
	r.must(err)
	var out []string
	for _, msg := range list {
		out = append(out, msg.Text)
	}
	return out
}

func TestRemoteMessagesWaitForTheRunner(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	r.away(stop)
	r.silent(a.ID)
	// The senders do not wait for a runner that is away.
	for _, text := range []string{"one", "two", "three"} {
		r.must(m.Send(t.Context(), a.ID, text, nil))
	}
	list, err := m.Messages(t.Context(), a.ID)
	r.must(err)
	if len(list) != 3 {
		t.Fatalf("waiting = %v", list)
	}
	r.must(m.Withdraw(t.Context(), a.ID, list[1].ID))
	if err := m.Withdraw(t.Context(), a.ID, list[1].ID); !errors.Is(err, store.ErrNotFound) {
		t.Fatalf("withdraw twice: %v", err)
	}
	// What is not stored fails at once.
	if err := m.Shell(t.Context(), a.ID, "ls"); !errors.Is(err, store.ErrUnavailable) {
		t.Fatalf("shell: %v", err)
	}
	if got := r.kept(m, a.ID); !slices.Equal(got, []string{"one", "three"}) {
		t.Fatalf("waiting = %v", got)
	}

	// The messages outlive the server.
	m = r.newServer()
	var mu sync.Mutex
	var ids []string
	end := r.hostOf(m, a.ID, func(c Command) { mu.Lock(); defer mu.Unlock(); ids = append(ids, c.ID) })
	defer end()
	eventually(t, "the messages to be delivered", func() bool {
		r.must(m.DeliverMessages(t.Context()))
		return len(r.kept(m, a.ID)) == 0
	})
	mu.Lock()
	defer mu.Unlock()
	if want := []string{list[0].ID, list[2].ID}; !slices.Equal(ids, want) {
		t.Fatalf("host took %v, want %v", ids, want)
	}
}

// A host whose answer arrives after the server gave up still counts.
func TestRemoteMessageTakenLate(t *testing.T) {
	t.Parallel()
	r, m, _, a, stop := runningSession(t, false)
	r.away(stop)
	r.must(m.Send(t.Context(), a.ID, "late", nil))
	list, err := m.Messages(t.Context(), a.ID)
	r.must(err)
	r.must(m.AckCommand(t.Context(), a.ID, list[0].ID))
	if got := r.kept(m, a.ID); len(got) != 0 {
		t.Fatalf("waiting = %v", got)
	}
	if err := m.AckCommand(t.Context(), a.ID, "unknown"); err == nil {
		t.Fatal("an unknown command was acknowledged")
	}
}

func TestQueueWithdraw(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	taken := q.Push("s", Command{ID: "a", Kind: "message"})
	if !q.Withdraw("s", "a", "withdrawn") || !q.Withdraw("s", "unknown", "") {
		t.Fatal("a command nobody has was not withdrawn")
	}
	var failed *CommandFailedError
	if err := taken(t.Context()); !errors.As(err, &failed) {
		t.Fatalf("taken = %v", err)
	}
	q.Push("s", Command{ID: "b", Kind: "message"})
	if len(q.Poll(t.Context(), "s", time.Second)) != 1 {
		t.Fatal("the host got no command")
	}
	if q.Withdraw("s", "b", "withdrawn") {
		t.Fatal("withdrew a command the host has")
	}
}
