package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/agent/stream"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// resume starts a host that resumes the session's conversation, recreating the
// worktree of a finished session first unless finish kept it. A chat only
// needs its project's repository to still be a directory.
//
// With refuseFinished a session that is finished once the resume claim is held
// is not resumed (ErrFinishedNotResumed). The check uses the session read under
// the claim, so it leaves no window after the caller's own read.
func (m *Manager) resume(ctx context.Context, a *model.AgentSession, refuseFinished bool) error {
	if a.RunnerID == model.LocalRunnerID && m.cfg.Spawn == nil {
		return errors.New("agent sessions have no host spawner")
	}
	// A second message waits for the resume in flight and then goes to its host.
	release, err := m.lockResume(ctx, a.ID)
	if err != nil {
		return err
	}
	defer release()
	// Whatever happens next must not be cut off by the client leaving.
	bg := context.WithoutCancel(ctx)
	// Another request may have resumed it while this one waited for the lock.
	cur, err := m.st.GetAgentSession(bg, a.ID)
	if err != nil {
		return err
	}
	if refuseFinished && cur.State == model.AgentFinished {
		return ErrFinishedNotResumed
	}
	if !m.hostGone(cur, time.Now()) || m.hostAlive(a.ID) {
		return nil
	}
	return m.resumeLocked(bg, cur, false)
}

// isResuming reports whether a resume or restart of the session is in flight.
func (m *Manager) isResuming(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.resuming[sessionID]
	return ok
}

// lockResume waits until no resume or restart of the session is in flight and
// then claims it. The returned function releases the claim.
func (m *Manager) lockResume(ctx context.Context, sessionID string) (func(), error) {
	for {
		m.mu.Lock()
		ch, busy := m.resuming[sessionID]
		if !busy {
			ch = make(chan struct{})
			m.resuming[sessionID] = ch
		}
		m.mu.Unlock()
		if !busy {
			return func() {
				m.mu.Lock()
				delete(m.resuming, sessionID)
				m.mu.Unlock()
				close(ch)
			}, nil
		}
		select {
		case <-ch:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// resumeLocked starts the host that resumes session a. The caller holds the
// resume claim (lockResume) and has checked that the session has no host.
func (m *Manager) resumeLocked(bg context.Context, a *model.AgentSession, restart bool) error {
	pl, err := m.sessionPlace(bg, a)
	if err != nil {
		return err
	}
	dir := a.WorktreePath
	upd := model.AgentSessionUpdate{}
	var recreated *Worktree
	var warnings []string
	var tree WorktreeState
	if !a.Help && a.Kind != model.AgentKindChat {
		var err error
		// Not knowing is not the same as gone: making the worktree again could
		// leave the work of this one behind.
		if tree, err = pl.worktrees.Check(bg, a.WorktreePath); err != nil {
			return err
		}
	}
	switch {
	case a.Help:
		// A help chat has no repository, only its empty directory.
		if !pl.remote() {
			if _, err := m.helpDir(); err != nil {
				return err
			}
		}
	case a.Kind == model.AgentKindChat:
		// A chat is never finished and has no worktree; it runs in the
		// project's repository, which must still be there, or in the
		// project's empty chat directory when it has none.
		if pl.remote() {
			// The runner refuses a directory it does not have.
			dir = pl.repo
		} else if err := m.checkChatDir(bg, a.ProjectID, pl.repo); err != nil {
			return err
		}
	case a.State == model.AgentFinished || !tree.Dir:
		repo := pl.repo
		if repo == "" {
			return fmt.Errorf("%w: the project has no repository path", store.ErrInvalid)
		}
		upd.ClearFinishedAt = a.State == model.AgentFinished
		// A checkout at the worktree path is continued as is, on its branch:
		// finish kept it (uncommitted changes), or a failed removal left it
		// unlisted by git. A missing one is made again, and so is a directory
		// without .git, which hooks of the agent wrote after the removal: an
		// agent started there finds no repository and makes a worktree of its
		// own that Merge never sees.
		if !tree.Dir || !tree.Git {
			if err := m.checkPlace(pl); err != nil {
				return err
			}
			var wt Worktree
			var moved []string
			var err error
			if a.State == model.AgentFinished {
				wt, moved, err = pl.worktrees.Recreate(bg, repo, a.WorktreePath, a.Branch)
			} else {
				// Not finished: the owner removed the directory by hand, so the
				// branch and its commits are most likely still there.
				wt, moved, err = pl.worktrees.Restore(bg, repo, a.WorktreePath, a.Branch, a.BaseCommit)
			}
			if err != nil {
				return fmt.Errorf("%w: recreate worktree: %v", store.ErrInvalid, err)
			}
			recreated = &wt
			// A kept worktree already has the files, and may have edits to them.
			// The worktree exists now, so a failure here is a warning, not a failed resume.
			if files, err := m.st.AgentSessionLocalFiles(bg, a.ID); err != nil {
				slog.Error("read local files setting", "session", a.ID, "err", err)
				warnings = []string{fmt.Sprintf("could not read local files setting: %v", err)}
			} else {
				warnings = pl.worktrees.CopyLocalFiles(bg, repo, wt.Path, files)
			}
			warnings = append(moved, warnings...)
			dir = wt.Path
			upd.WorktreePath, upd.Branch, upd.BaseCommit = &wt.Path, &wt.Branch, &wt.BaseCommit
		}
	}
	starting, empty, now := model.AgentStarting, "", time.Now()
	if restart {
		empty = store.RestartStartingDetail
	}
	upd.State, upd.StateDetail, upd.HostSeenAt = &starting, &empty, &now
	if err := m.st.UpdateAgentSession(bg, a.ID, upd); err != nil {
		return err
	}
	if recreated != nil {
		payload, _ := json.Marshal(map[string]string{"worktree": recreated.Path, "branch": recreated.Branch, "base_commit": recreated.BaseCommit})
		if err := m.st.AppendHostEvent(bg, a.ID, "host/worktree", payload, m.spoolMaxSeq(a.ID)); err != nil {
			slog.Error("record recreated worktree", "session", a.ID, "err", err)
		}
		m.appendWarnings(bg, a.ID, warnings)
		// Taken by the host that starts next (hostInfo).
		m.mu.Lock()
		m.resumeNotes[a.ID] = RecreatedWorktreeNote(recreated.Path, recreated.Branch)
		m.mu.Unlock()
	}
	proc, err := m.launchHost(bg, pl, a, dir)
	if err != nil {
		reason := fmt.Sprintf("start host: %v", err)
		failed := model.AgentFailed
		if uerr := m.st.UpdateAgentSession(bg, a.ID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason}); uerr != nil {
			slog.Error("mark agent session failed", "session", a.ID, "err", uerr)
		}
		m.Notify(a.ID)
		return fmt.Errorf("%w: %s", ErrNotReachable, reason)
	}
	if proc.PID != 0 {
		if err := m.st.UpdateAgentSession(bg, a.ID, model.AgentSessionUpdate{HostPID: &proc.PID}); err != nil {
			return err
		}
	}
	m.Notify(a.ID)
	return nil
}

// Answer delivers the owner's reply to a permission or question request. A
// request that was answered already, or whose host is gone, is
// store.ErrConflict.
func (m *Manager) Answer(ctx context.Context, sessionID, requestID string, a stream.Answer) error {
	if requestID == "" {
		return fmt.Errorf("%w: request_id must not be empty", store.ErrInvalid)
	}
	if a.Behavior != "allow" && a.Behavior != "deny" {
		return fmt.Errorf("%w: behavior must be allow or deny", store.ErrInvalid)
	}
	sess, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if m.hostGone(sess, time.Now()) && !m.hostAlive(sessionID) {
		return fmt.Errorf("%w: the request can no longer be answered", store.ErrConflict)
	}
	if err := m.reachable(ctx, sess); err != nil {
		return err
	}
	reqSeq, err := m.st.AgentRequestSeq(ctx, sessionID, requestID)
	if err != nil {
		return err
	}
	key := sessionID + "/" + requestID
	m.mu.Lock()
	seq, held := m.answering[key]
	busy := held && seq >= reqSeq
	if !busy {
		m.answering[key] = reqSeq
	}
	m.mu.Unlock()
	if busy {
		return fmt.Errorf("%w: Already answered", store.ErrConflict)
	}
	release := func() {
		m.mu.Lock()
		if m.answering[key] == reqSeq {
			delete(m.answering, key)
		}
		m.mu.Unlock()
	}
	done, err := m.st.PendingAnswerExists(ctx, sessionID, requestID)
	if err != nil {
		release()
		return err
	}
	if done {
		return fmt.Errorf("%w: Already answered", store.ErrConflict)
	}
	if err := m.queue.Push(sessionID, Command{Kind: "answer", Line: stream.ControlResponse(requestID, a)})(ctx); err != nil {
		release()
		return err
	}
	return nil
}

// Interrupt stops the current turn of a session whose host is up.
func (m *Manager) Interrupt(ctx context.Context, sessionID string) error {
	sess, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if m.hostGone(sess, time.Now()) && !m.hostAlive(sessionID) {
		return ErrNotReachable
	}
	if err := m.reachable(ctx, sess); err != nil {
		return err
	}
	// The owner took the turn over: a pending auto resume would otherwise
	// send a message into whatever they do next.
	if err := m.st.ClearAgentResume(ctx, sessionID); err != nil {
		return err
	}
	return m.queue.Push(sessionID, Command{Kind: "interrupt", Line: stream.Interrupt(newRandomUUID())})(ctx)
}

// Stop tells the session's host to end. It does not wait: the host may be
// gone already, and the command then expires in the queue. A start that still
// waits for its runner is undone instead.
func (m *Manager) Stop(sessionID string) { m.pushStop(sessionID) }

// pushStop is Stop that returns the ID of the command, empty when a start was
// undone instead.
func (m *Manager) pushStop(sessionID string) string {
	if m.cancelStart(sessionID) {
		return ""
	}
	c := Command{ID: ulid.Make().String(), Kind: "stop"}
	m.queue.Push(sessionID, c)
	return c.ID
}

// errHostWillNotStop is returned by Restart when the old host did not exit, so
// no second host was started beside it. It counts as not reachable (503).
var errHostWillNotStop = fmt.Errorf("%w: the agent host did not stop", ErrNotReachable)

// restartable reports whether a session may be restarted: its host is up and
// the agent waits for the owner (idle), so no turn is cut off.
func (m *Manager) restartable(a *model.AgentSession) error {
	if a.State != model.AgentIdle {
		return fmt.Errorf("%w: only an idle session can be restarted (it is %s)", store.ErrConflict, a.State)
	}
	if m.hostGone(a, time.Now()) && !m.hostAlive(a.ID) {
		return fmt.Errorf("%w: the session has no host to restart", store.ErrConflict)
	}
	return nil
}

// Restart stops the host of an idle session and starts a new one that resumes
// the same conversation, so settings claude reads only at startup are read
// again (restart design 3.1). It returns once the new host is spawned.
func (m *Manager) Restart(ctx context.Context, sessionID string) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if err := m.needHost(ctx, a); err != nil {
		return err
	}
	if err := m.restartable(a); err != nil {
		return err
	}
	// A Send or another Restart meanwhile waits here instead of starting a
	// second host.
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	// Whatever happens next must not be cut off by the client leaving: half a
	// restart would leave the session without a host.
	bg := context.WithoutCancel(ctx)
	cur, err := m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	// Another restart may have finished while this one waited for the claim.
	if err := m.restartable(cur); err != nil {
		return err
	}
	// A late host/exit after the new host/start would mark the new run failed,
	// so the old host must be gone, in the store too, before the new one starts.
	if !m.stopAndWait(bg, *cur) || !m.waitHostGone(bg, sessionID, nil) {
		slog.Warn("agent host did not stop at restart", "session", sessionID)
		return errHostWillNotStop
	}
	// The owner took the session over: a pending auto resume would otherwise
	// send a message into whatever they do next.
	if err := m.st.ClearAgentResume(bg, sessionID); err != nil {
		return err
	}
	cur, err = m.st.GetAgentSession(bg, sessionID)
	if err != nil {
		return err
	}
	return m.resumeLocked(bg, cur, true)
}

// RestartAfterTurn restarts the session once its turn is over (restart design
// 3.2): at once when it is idle, else when it next becomes idle. The request is
// kept in memory only, so a server restart drops it. A session without a host
// is store.ErrConflict.
func (m *Manager) RestartAfterTurn(ctx context.Context, sessionID string) error {
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	switch a.State {
	case model.AgentIdle:
		return m.Restart(ctx, sessionID)
	case model.AgentStopped, model.AgentFailed, model.AgentFinished:
		return fmt.Errorf("%w: the session has no host to restart (it is %s)", store.ErrConflict, a.State)
	}
	m.mu.Lock()
	m.restartAfter[sessionID] = struct{}{}
	m.mu.Unlock()
	return nil
}

// runPendingRestart carries out a restart requested with RestartAfterTurn once
// the session is idle, and drops it when the session ended without a host. It
// runs after the host's events were stored, which is where the state changes.
func (m *Manager) runPendingRestart(sessionID string) {
	m.mu.Lock()
	_, pending := m.restartAfter[sessionID]
	m.mu.Unlock()
	if !pending {
		return
	}
	a, err := m.st.GetAgentSession(context.Background(), sessionID)
	if err != nil {
		return
	}
	switch a.State {
	case model.AgentIdle, model.AgentStopped, model.AgentFailed, model.AgentFinished:
	default:
		return
	}
	// Two stored batches may both see the idle state; only one takes the request.
	m.mu.Lock()
	_, taken := m.restartAfter[sessionID]
	delete(m.restartAfter, sessionID)
	m.mu.Unlock()
	if !taken || a.State != model.AgentIdle {
		return
	}
	// Not tied to the host's upload request, which the restart ends.
	go func() {
		if err := m.Restart(context.Background(), sessionID); err != nil {
			slog.Warn("restart after turn", "session", sessionID, "err", err)
		}
	}()
}
