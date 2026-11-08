// Package agent runs claude conversations on tasks: the server-side manager
// and the command queue its hosts poll.
package agent

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/fuda/internal/model"
)

// Command is an instruction for a session's host (design 4.3).
type Command = model.AgentCommand

// ErrNotReachable is returned when no host acknowledged a command in time.
var ErrNotReachable = errors.New("the agent is not reachable")

// CommandFailedError is returned when the host took a command but could not
// carry it out, and said why (an image it could not fetch, say). Unlike
// ErrNotReachable the host is alive, so the sender gets the reason.
type CommandFailedError struct{ Reason string }

func (e *CommandFailedError) Error() string { return e.Reason }

// defaultAckTimeout is how long a command waits for its host (design 4.3).
const defaultAckTimeout = 15 * time.Second

type queued struct {
	cmd       Command
	deadline  time.Time
	delivered bool
	acked     chan struct{}
	// failure is set, before acked is closed, when the host reports that it
	// could not carry the command out.
	failure string
}

// Queue holds the commands waiting for each session's host, in memory. A
// command is handed to a host once; it leaves the queue when the host
// acknowledges it or when its wait runs out, so it is never delivered twice.
type Queue struct {
	ackTimeout time.Duration

	mu       sync.Mutex
	sessions map[string][]*queued
	// wake is closed and replaced when a command arrives for the session.
	wake map[string]chan struct{}
}

// NewQueue returns an empty queue.
func NewQueue() *Queue {
	return NewQueueWithAckTimeout(defaultAckTimeout)
}

// NewQueueWithAckTimeout returns an empty queue that waits up to ackTimeout
// for a host to acknowledge a command. A non-positive timeout uses the
// production default.
func NewQueueWithAckTimeout(ackTimeout time.Duration) *Queue {
	if ackTimeout <= 0 {
		ackTimeout = defaultAckTimeout
	}
	return &Queue{ackTimeout: ackTimeout, sessions: map[string][]*queued{}, wake: map[string]chan struct{}{}}
}

// Push queues c for the session's host, giving it an ID when it has none.
// wait returns nil once the host acknowledged it, ErrNotReachable when that
// did not happen in time, or ctx's error. In the last two cases the command
// is removed.
func (q *Queue) Push(sessionID string, c Command) (wait func(ctx context.Context) error) {
	return q.push(sessionID, c, q.ackTimeout)
}

// PushAfterStart is Push for a command sent right after the server started the
// session's host. The host needs its login shell environment and claude up
// before it can acknowledge anything, so the wait is startWait longer than a
// normal one. It is a fixed allowance, not a signal from the host: a host that
// never starts still fails the command with ErrNotReachable at the end of it.
func (q *Queue) PushAfterStart(sessionID string, c Command, startWait time.Duration) (wait func(ctx context.Context) error) {
	return q.push(sessionID, c, q.ackTimeout+max(startWait, 0))
}

func (q *Queue) push(sessionID string, c Command, timeout time.Duration) (wait func(ctx context.Context) error) {
	if c.ID == "" {
		c.ID = ulid.Make().String()
	}
	e := &queued{cmd: c, deadline: time.Now().Add(timeout), acked: make(chan struct{})}
	q.mu.Lock()
	q.dropAllExpiredLocked(time.Now())
	q.sessions[sessionID] = append(q.sessions[sessionID], e)
	if w, ok := q.wake[sessionID]; ok {
		close(w)
		delete(q.wake, sessionID)
	}
	q.mu.Unlock()

	return func(ctx context.Context) error {
		timer := time.NewTimer(time.Until(e.deadline))
		defer timer.Stop()
		select {
		case <-e.acked:
			return e.result()
		case <-timer.C:
			if q.remove(sessionID, e) {
				return ErrNotReachable
			}
			return e.result() // acked at the last moment
		case <-ctx.Done():
			if q.remove(sessionID, e) {
				return ctx.Err()
			}
			return e.result()
		}
	}
}

// result is what wait reports once e left the queue through Ack or Fail.
func (e *queued) result() error {
	if e.failure != "" {
		return &CommandFailedError{Reason: e.failure}
	}
	return nil
}

// remove takes e out of the queue. It reports false when e was already acked.
func (q *Queue) remove(sessionID string, e *queued) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	list := q.sessions[sessionID]
	for i, x := range list {
		if x == e {
			q.setLocked(sessionID, append(list[:i:i], list[i+1:]...))
			return true
		}
	}
	return false
}

func (q *Queue) setLocked(sessionID string, list []*queued) {
	if len(list) == 0 {
		delete(q.sessions, sessionID)
		return
	}
	q.sessions[sessionID] = list
}

// dropExpiredLocked removes commands whose wait ran out, including those
// nobody waits for (a stop).
func (q *Queue) dropExpiredLocked(sessionID string, now time.Time) {
	list := q.sessions[sessionID]
	kept := list[:0:0]
	for _, e := range list {
		if now.Before(e.deadline) {
			kept = append(kept, e)
		}
	}
	q.setLocked(sessionID, kept)
}

// dropAllExpiredLocked is dropExpiredLocked for every session. A stop for a
// session that is gone (its task was deleted) is never followed by a Push or
// Poll for that session, so only a sweep of all sessions removes it.
func (q *Queue) dropAllExpiredLocked(now time.Time) {
	for id := range q.sessions {
		q.dropExpiredLocked(id, now)
	}
}

// Poll returns the session's commands that were not handed out yet, in
// order. With none queued it waits up to wait for one, or until ctx ends.
func (q *Queue) Poll(ctx context.Context, sessionID string, wait time.Duration) []Command {
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		q.mu.Lock()
		q.dropAllExpiredLocked(time.Now())
		var out []Command
		for _, e := range q.sessions[sessionID] {
			if !e.delivered {
				e.delivered = true
				out = append(out, e.cmd)
			}
		}
		if len(out) > 0 {
			q.mu.Unlock()
			return out
		}
		w, ok := q.wake[sessionID]
		if !ok {
			w = make(chan struct{})
			q.wake[sessionID] = w
		}
		q.mu.Unlock()
		select {
		case <-w:
		case <-timer.C:
			return nil
		case <-ctx.Done():
			return nil
		}
	}
}

// Ack confirms that the host wrote the command. It reports false for a
// command that is not queued (unknown, already acked, or timed out).
func (q *Queue) Ack(sessionID, commandID string) bool {
	return q.finish(sessionID, commandID, "")
}

// Fail tells the sender that the host took the command but could not carry it
// out. It reports false for a command that is not queued, like Ack.
func (q *Queue) Fail(sessionID, commandID, reason string) bool {
	if reason == "" {
		reason = "the agent could not carry out the command"
	}
	return q.finish(sessionID, commandID, reason)
}

// Discard fails every command still queued for the session, so their senders
// hear of it now instead of at the end of their wait. It drops what a host
// that is gone left behind, which a new host would otherwise take as its own.
func (q *Queue) Discard(sessionID, reason string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	for _, e := range q.sessions[sessionID] {
		e.failure = reason
		close(e.acked)
	}
	delete(q.sessions, sessionID)
}

func (q *Queue) finish(sessionID, commandID, failure string) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	list := q.sessions[sessionID]
	for i, e := range list {
		if e.cmd.ID == commandID {
			q.setLocked(sessionID, append(list[:i:i], list[i+1:]...))
			e.failure = failure
			close(e.acked)
			return true
		}
	}
	return false
}
