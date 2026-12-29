package agent

import (
	"context"
	"log/slog"
	"syscall"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// stopHost ends a host that failed to start and waits until it has exited:
// SIGTERM, then SIGKILL after StopGrace. A host that already exited is left
// alone, since its pid may be reused. It reports false when the host is
// known to still be running afterwards.
func (m *Manager) stopHost(proc HostProcess) bool {
	if proc.Stop != nil {
		return proc.Stop(context.Background())
	}
	if proc.PID <= 0 {
		return true
	}
	exited := func(wait time.Duration) bool {
		if proc.Done == nil {
			return false
		}
		// Check first: with wait 0 the timer and Done would race in select.
		select {
		case <-proc.Done:
			return true
		default:
		}
		t := time.NewTimer(wait)
		defer t.Stop()
		select {
		case <-proc.Done:
			return true
		case <-t.C:
			return false
		}
	}
	send := func(sig syscall.Signal) {
		if proc.Signal != nil {
			_ = proc.Signal(sig)
			return
		}
		m.cfg.Kill(proc.PID, sig)
	}
	if exited(0) {
		return true
	}
	send(syscall.SIGTERM)
	if exited(m.cfg.StopGrace) {
		return true
	}
	send(syscall.SIGKILL)
	if exited(m.cfg.StopGrace) {
		return true
	}
	slog.Warn("agent host did not exit", "pid", proc.PID)
	// Without a Done channel the exit cannot be observed; carry on.
	return proc.Done == nil
}

// awaitPoll notes that a host is about to start for the session, and ends the
// polls the previous host left open.
func (m *Manager) awaitPoll(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.queue.EndPolls(sessionID)
	m.awaitingPoll[sessionID] = struct{}{}
	delete(m.procs, sessionID)
}

func (m *Manager) spawnHost(sessionID string) (HostProcess, error) {
	// A host can poll before Spawn returns, so mark it before starting it.
	m.awaitPoll(sessionID)
	p, err := m.cfg.Spawn(sessionID)
	m.mu.Lock()
	if err != nil {
		delete(m.awaitingPoll, sessionID)
	} else {
		m.procs[sessionID] = p
	}
	m.mu.Unlock()
	return p, err
}

func (m *Manager) hostAwaitingPoll(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, waiting := m.awaitingPoll[sessionID]
	if p, ok := m.procs[sessionID]; ok && p.Done != nil {
		select {
		case <-p.Done:
			delete(m.awaitingPoll, sessionID)
			return false
		default:
		}
	}
	return waiting
}

// hostAlive reports whether this server started the session's host and it has
// not exited.
func (m *Manager) hostAlive(sessionID string) bool {
	m.mu.Lock()
	p, ok := m.procs[sessionID]
	m.mu.Unlock()
	if !ok || p.Done == nil {
		return false
	}
	select {
	case <-p.Done:
		return false
	default:
		return true
	}
}

// hostStaleAfter is how long a host may stay silent before it counts as gone
// (design 4.3). Hosts poll every 25 seconds.
const hostStaleAfter = 60 * time.Second

// hostMissedLimit is how many heartbeats in a row of a Remote Runner must leave
// out a session before its host counts as gone. One can be written just before
// the host starts.
const hostMissedLimit = 2

// onRemote reports whether the session runs on another machine.
func onRemote(a *model.AgentSession) bool {
	return a.RunnerID != "" && a.RunnerID != model.LocalRunnerID
}

// hostGone reports whether the session has no host: it ended, or nothing was
// heard from it for hostStaleAfter. A session that never heard from its host
// is measured from its creation (or the last resume, which sets host_seen_at).
func (m *Manager) hostGone(a *model.AgentSession, now time.Time) bool {
	switch a.State {
	case model.AgentStopped, model.AgentFailed, model.AgentFinished:
		return true
	}
	// An open poll means the host is connected now, however slow the
	// machine made its last report (design 4.3).
	if m.queue.Polling(a.ID) {
		return false
	}
	if onRemote(a) && a.HostMissed < hostMissedLimit {
		// Silence alone says nothing about a machine that may be away: only its
		// runner can tell that the host is gone.
		return false
	}
	return m.silent(a, now)
}

// silent reports whether nothing was heard from the session's host for
// hostStaleAfter.
func (m *Manager) silent(a *model.AgentSession, now time.Time) bool {
	seen := a.CreatedAt
	if a.HostSeenAt != nil {
		seen = *a.HostSeenAt
	}
	// A host cannot poll a server that was down, so for the first
	// hostStaleAfter after a start every host counts as seen at the start.
	if seen.Before(m.started) {
		seen = m.started
	}
	return now.Sub(seen) > hostStaleAfter
}
