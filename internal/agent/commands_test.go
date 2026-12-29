package agent

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"
)

func TestNewQueueWithAckTimeout(t *testing.T) {
	t.Parallel()
	if got := NewQueueWithAckTimeout(time.Minute).ackTimeout; got != time.Minute {
		t.Errorf("ack timeout = %v, want %v", got, time.Minute)
	}
	if got := NewQueueWithAckTimeout(0).ackTimeout; got != defaultAckTimeout {
		t.Errorf("default ack timeout = %v, want %v", got, defaultAckTimeout)
	}
}

func TestPushWaitsForAck(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	wait := q.Push("s1", Command{Kind: "message", Line: json.RawMessage(`{"type":"user"}`)})
	done := make(chan error, 1)
	go func() { done <- wait(t.Context()) }()

	got := q.Poll(t.Context(), "s1", time.Second)
	if len(got) != 1 || got[0].Kind != "message" || got[0].ID == "" {
		t.Fatalf("poll = %+v", got)
	}
	select {
	case err := <-done:
		t.Fatalf("wait returned before ack: %v", err)
	case <-time.After(50 * time.Millisecond):
	}
	if !q.Ack("s1", got[0].ID) {
		t.Fatal("ack of a known command = false")
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("wait = %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not return after ack")
	}
	if q.Ack("s1", got[0].ID) {
		t.Error("second ack = true")
	}
}

func TestDiscardFailsQueuedCommands(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	wait := q.Push("s1", Command{Kind: "message"})
	other := q.Push("s2", Command{Kind: "message"})
	q.Discard("s1", "rewound")
	var failed *CommandFailedError
	if err := wait(t.Context()); !errors.As(err, &failed) || failed.Reason != "rewound" {
		t.Fatalf("wait = %v, want CommandFailedError(rewound)", err)
	}
	if got := q.Poll(t.Context(), "s1", 10*time.Millisecond); len(got) != 0 {
		t.Errorf("poll after discard = %+v", got)
	}
	if got := q.Poll(t.Context(), "s2", time.Second); len(got) != 1 {
		t.Errorf("other session's commands = %+v, want 1", got)
	}
	_ = other
}

func TestPushTimesOut(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	q.ackTimeout = 50 * time.Millisecond
	wait := q.Push("s1", Command{Kind: "message"})
	if err := wait(t.Context()); !errors.Is(err, ErrNotReachable) {
		t.Fatalf("wait = %v, want ErrNotReachable", err)
	}
	// The command is gone, so a later host never delivers it.
	if got := q.Poll(t.Context(), "s1", 0); len(got) != 0 {
		t.Fatalf("poll after timeout = %+v", got)
	}
}

func TestPollReturnsQueued(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	q.Push("s1", Command{Kind: "message", Line: json.RawMessage(`1`)})
	q.Push("s1", Command{Kind: "interrupt", Line: json.RawMessage(`2`)})
	q.Push("s2", Command{Kind: "stop"})

	got := q.Poll(t.Context(), "s1", 0)
	if len(got) != 2 || got[0].Kind != "message" || got[1].Kind != "interrupt" {
		t.Fatalf("poll = %+v", got)
	}
	// Delivered commands are not handed out twice.
	if again := q.Poll(t.Context(), "s1", 0); len(again) != 0 {
		t.Fatalf("second poll = %+v", again)
	}
	if other := q.Poll(t.Context(), "s2", 0); len(other) != 1 || other[0].Kind != "stop" {
		t.Fatalf("s2 poll = %+v", other)
	}
}

func TestPollWaits(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	go func() {
		time.Sleep(50 * time.Millisecond)
		q.Push("s1", Command{Kind: "message"})
	}()
	start := time.Now()
	got := q.Poll(t.Context(), "s1", 5*time.Second)
	if len(got) != 1 {
		t.Fatalf("poll = %+v", got)
	}
	if d := time.Since(start); d > 2*time.Second {
		t.Errorf("poll took %v, the push did not wake it", d)
	}

	// Without a push the poll ends at its wait, and early when ctx ends.
	start = time.Now()
	if got := q.Poll(t.Context(), "s1", 50*time.Millisecond); len(got) != 0 {
		t.Fatalf("empty poll = %+v", got)
	}
	if d := time.Since(start); d < 40*time.Millisecond {
		t.Errorf("empty poll returned after %v", d)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	start = time.Now()
	q.Poll(ctx, "s1", 5*time.Second)
	if d := time.Since(start); d > time.Second {
		t.Errorf("cancelled poll took %v", d)
	}
}

func TestFailReportsReasonToSender(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	wait := q.Push("s1", Command{Kind: "message", Line: json.RawMessage(`{"type":"user"}`)})
	got := q.Poll(t.Context(), "s1", time.Second)
	if len(got) != 1 {
		t.Fatalf("poll = %+v", got)
	}
	if !q.Fail("s1", got[0].ID, "image gone") {
		t.Fatal("fail of a known command = false")
	}
	var failed *CommandFailedError
	if err := wait(t.Context()); !errors.As(err, &failed) || failed.Reason != "image gone" {
		t.Fatalf("wait = %v, want a CommandFailedError with the reason", err)
	}
	if q.Fail("s1", got[0].ID, "again") {
		t.Error("second fail = true")
	}
}

func TestPushAfterStartWaitsLonger(t *testing.T) {
	t.Parallel()
	q := NewQueueWithAckTimeout(50 * time.Millisecond)
	plain := q.Push("s1", Command{Kind: "message"})
	late := q.PushAfterStart("s2", Command{Kind: "message"}, 2*time.Second)
	lateDone := make(chan error, 1)
	go func() { lateDone <- late(t.Context()) }()

	if err := plain(t.Context()); !errors.Is(err, ErrNotReachable) {
		t.Fatalf("plain wait = %v, want ErrNotReachable", err)
	}
	// Past the plain timeout, the host starts and acks.
	time.Sleep(150 * time.Millisecond)
	got := q.Poll(t.Context(), "s2", time.Second)
	if len(got) != 1 || !q.Ack("s2", got[0].ID) {
		t.Fatalf("poll = %+v", got)
	}
	if err := <-lateDone; err != nil {
		t.Fatalf("late wait = %v, want nil", err)
	}
}

func TestPushAfterStartStillTimesOut(t *testing.T) {
	t.Parallel()
	q := NewQueueWithAckTimeout(20 * time.Millisecond)
	wait := q.PushAfterStart("s1", Command{Kind: "message"}, 40*time.Millisecond)
	if err := wait(t.Context()); !errors.Is(err, ErrNotReachable) {
		t.Fatalf("wait = %v, want ErrNotReachable", err)
	}
}

func TestExpiredCommandsOfOtherSessionsAreDropped(t *testing.T) {
	t.Parallel()
	q := NewQueueWithAckTimeout(10 * time.Millisecond)
	// Nobody waits for a stop, and its session never sees another Push or Poll
	// (the task was deleted).
	q.Push("gone", Command{Kind: "stop"})
	time.Sleep(30 * time.Millisecond)
	q.Push("other", Command{Kind: "interrupt"})
	q.mu.Lock()
	_, left := q.sessions["gone"]
	q.mu.Unlock()
	if left {
		t.Error("expired stop of another session is still queued")
	}
}

func TestPushKeepsWaitingWhileHostIsAlive(t *testing.T) {
	t.Parallel()
	q := NewQueueWithAckTimeout(40 * time.Millisecond)
	q.SetAlive(func(string) bool { return true })
	wait := q.Push("s1", Command{Kind: "message"})
	done := make(chan error, 1)
	go func() { done <- wait(t.Context()) }()

	// The host takes the command late, and acks later still: both are past
	// several ack timeouts, yet the command must neither fail nor be lost.
	time.Sleep(120 * time.Millisecond)
	got := q.Poll(t.Context(), "s1", time.Second)
	if len(got) != 1 {
		t.Fatalf("poll = %+v, want the command that waited", got)
	}
	time.Sleep(120 * time.Millisecond)
	select {
	case err := <-done:
		t.Fatalf("wait returned %v before the ack", err)
	default:
	}
	if !q.Ack("s1", got[0].ID) {
		t.Fatal("ack of a delivered command that outlived the ack timeout = false")
	}
	if err := <-done; err != nil {
		t.Fatalf("wait = %v", err)
	}
	// Delivered once only.
	if again := q.Poll(t.Context(), "s1", 10*time.Millisecond); len(again) != 0 {
		t.Errorf("second poll = %+v, want none", again)
	}
}

func TestPushFailsOnceHostIsGone(t *testing.T) {
	t.Parallel()
	q := NewQueueWithAckTimeout(40 * time.Millisecond)
	var gone atomic.Bool
	q.SetAlive(func(string) bool { return !gone.Load() })
	wait := q.Push("s1", Command{Kind: "message"})
	done := make(chan error, 1)
	go func() { done <- wait(t.Context()) }()
	time.Sleep(100 * time.Millisecond)
	gone.Store(true)
	select {
	case err := <-done:
		if !errors.Is(err, ErrNotReachable) {
			t.Fatalf("wait = %v, want ErrNotReachable", err)
		}
	case <-time.After(time.Second):
		t.Fatal("wait did not end after the host was gone")
	}
}

func TestPollingIsTracked(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	if q.Polling("s1") {
		t.Fatal("polling before any poll")
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { q.Poll(ctx, "s1", time.Minute); close(done) }()
	deadline := time.Now().Add(time.Second)
	for !q.Polling("s1") {
		if time.Now().After(deadline) {
			t.Fatal("open poll not reported")
		}
		time.Sleep(time.Millisecond)
	}
	cancel()
	<-done
	if q.Polling("s1") {
		t.Error("polling after the poll ended")
	}
}

// The connection of a host that exited can look open for a while, so its last
// poll must not take a command that is meant for the next host.
func TestEndPollsLeavesCommandsForTheNextHost(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	old := make(chan []Command, 1)
	go func() { old <- q.Poll(t.Context(), "s1", 10*time.Second) }()
	for !q.Polling("s1") {
		time.Sleep(time.Millisecond)
	}
	// A poll of the old host that was accepted but does not wait yet.
	late := q.pollEpoch("s1")
	q.EndPolls("s1")
	q.Push("s1", Command{Kind: "message"})
	select {
	case got := <-old:
		if len(got) != 0 {
			t.Errorf("the ended poll took %+v", got)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the ended poll still waits")
	}
	if got := q.pollFrom(t.Context(), "s1", time.Second, late); len(got) != 0 {
		t.Errorf("the late poll took %+v", got)
	}
	if got := q.Poll(t.Context(), "s1", time.Second); len(got) != 1 {
		t.Errorf("the next host's poll = %+v, want the message", got)
	}
}

func TestPollThatWasCutOffTakesNothing(t *testing.T) {
	t.Parallel()
	q := NewQueue()
	q.Push("s1", Command{Kind: "message"})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := q.Poll(ctx, "s1", time.Second); len(got) != 0 {
		t.Errorf("poll that was cut off took %+v", got)
	}
	if got := q.Poll(t.Context(), "s1", time.Second); len(got) != 1 {
		t.Errorf("next poll = %+v, want the message", got)
	}
}
