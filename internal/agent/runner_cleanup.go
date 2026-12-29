package agent

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// removeRemote removes a worktree on a Remote Runner that is no longer needed,
// now or once the runner is back. The row comes first, so a restart of the
// server does not lose the worktree. False means that the worktree stays, for
// example because it has uncommitted changes.
func (m *Manager) removeRemote(ctx context.Context, c model.RunnerCleanup) bool {
	ctx = withoutWork(ctx)
	err := m.st.AddRunnerCleanup(ctx, c)
	if errors.Is(err, store.ErrRunnerRevoked) {
		// The worktree is the owner's to remove, and keptNote names it.
		return false
	}
	if err != nil {
		slog.Error("record worktree to remove", "session", c.SessionID, "path", c.WorktreePath, "err", err)
		return false
	}
	return m.cleanRunners(ctx, false, func(o *model.RunnerCleanup) bool {
		return o.RunnerID == c.RunnerID && o.WorktreePath == c.WorktreePath
	})
}

// CleanRunners removes the worktrees whose runner is back. A comment on the
// task names one that has to stay, since the comment about the end of the
// session said that it would go.
func (m *Manager) CleanRunners(ctx context.Context) {
	m.cleanRunners(ctx, true, func(*model.RunnerCleanup) bool { return true })
}

// RunCleaner calls CleanRunners every interval until ctx ends.
func (m *Manager) RunCleaner(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			m.CleanRunners(ctx)
		}
	}
}

// cleanRunners reports whether no worktree was refused. With tell it comments
// on the task about each that was.
func (m *Manager) cleanRunners(ctx context.Context, tell bool, take func(*model.RunnerCleanup) bool) bool {
	open, err := m.st.OpenRunnerCleanups(ctx)
	if err != nil {
		slog.Error("list worktrees to remove", "err", err)
		return true
	}
	ok := true
	for i := range open {
		if c := &open[i]; take(c) && !m.cleanRunner(ctx, c, tell) {
			ok = false
		}
	}
	return ok
}

// cleanRunner does one row. It stays open while the runner cannot be reached.
// A worktree the runner refuses to remove is left to the owner, with the
// reason in the row, and false is returned.
func (m *Manager) cleanRunner(ctx context.Context, c *model.RunnerCleanup, tell bool) bool {
	pl := m.there(c.ProjectID, c.RunnerID, c.RepoPath)
	if m.runnerAway(ctx, pl) {
		return true
	}
	note, comment := "", ""
	if err := m.removeCleanup(ctx, pl, c); err != nil {
		if offline(err) || ctx.Err() != nil {
			return true
		}
		slog.Warn("worktree on a runner was kept", "runner", c.RunnerID, "path", c.WorktreePath, "err", err)
		note = err.Error()
		if tell {
			comment = keptComment + "`" + c.WorktreePath + "` (" + note + ")"
		}
	}
	if err := m.st.CloseRunnerCleanup(ctx, c.ID, note, comment); err != nil {
		slog.Error("record removed worktree", "path", c.WorktreePath, "err", err)
	}
	return note == ""
}

func (m *Manager) removeCleanup(ctx context.Context, pl *place, c *model.RunnerCleanup) error {
	// The host may still write into the tree. Its session is over.
	hosts := RemoteHosts{pl.q}
	live, err := hosts.Live(ctx)
	if err != nil {
		return err
	}
	if slices.Contains(live, c.SessionID) {
		if err := hosts.Stop(ctx, c.SessionID); err != nil {
			return err
		}
	}
	return removeByStep(ctx, pl, c)
}

// removeByStep removes a worktree, and its branch when nothing on it would be
// lost.
func removeByStep(ctx context.Context, pl *place, c *model.RunnerCleanup) error {
	switch c.Step {
	case model.CleanupMerged:
		main, err := pl.repos.MainBranch(ctx, c.RepoPath)
		if err != nil {
			return err
		}
		return pl.worktrees.RemoveMerged(ctx, c.RepoPath, c.WorktreePath, c.Branch, main)
	case model.CleanupPRMerged:
		return pl.worktrees.RemovePRMerged(ctx, c.RepoPath, c.WorktreePath, c.Branch, c.Target)
	case model.CleanupForce:
		return pl.worktrees.RemoveForce(ctx, c.RepoPath, c.WorktreePath, c.Branch)
	}
	return pl.worktrees.Remove(ctx, c.RepoPath, c.WorktreePath, c.Branch, false)
}

// keptNote names the worktrees that stay, for the comment about the end of the
// sessions.
func (m *Manager) keptNote(ctx context.Context, sessions []model.AgentSession, kept []string) string {
	var here []string
	left := ""
	for _, path := range kept {
		name := ""
		if i := slices.IndexFunc(sessions, func(a model.AgentSession) bool {
			return a.WorktreePath == path && a.State != model.AgentFinished
		}); i >= 0 {
			var err error
			if name, err = m.st.RevokedRunner(ctx, sessions[i].RunnerID); err != nil {
				slog.Error("look for the runner of a kept worktree", "path", path, "err", err)
			}
		}
		if name == "" {
			here = append(here, path)
			continue
		}
		left += " The worktree `" + path + "` is left on the revoked runner " + name + "."
	}
	if len(here) == 0 {
		return left
	}
	return " Worktrees kept (uncommitted changes, or the agent did not stop): `" + strings.Join(here, "`, `") + "`." + left
}

// laterNote names the worktrees of the sessions that wait for their runner, for
// the comment about the end of the sessions.
func (m *Manager) laterNote(ctx context.Context, sessions []model.AgentSession) string {
	if !slices.ContainsFunc(sessions, func(a model.AgentSession) bool { return a.RunnerID != model.LocalRunnerID }) {
		return ""
	}
	open, err := m.st.OpenRunnerCleanups(ctx)
	if err != nil {
		slog.Error("list worktrees to remove", "err", err)
		return ""
	}
	var paths []string
	for _, c := range open {
		if slices.ContainsFunc(sessions, func(a model.AgentSession) bool { return a.ID == c.SessionID }) {
			paths = append(paths, c.WorktreePath)
		}
	}
	if len(paths) == 0 {
		return ""
	}
	return " Worktrees that are removed when their runner is back: `" + strings.Join(paths, "`, `") + "`."
}

// stopRemoteAndWait is stopAndWait for a session on a Remote Runner. It never
// signals a process itself. A runner that is away counts as stopped: the
// session is over on the server then, its host is told so at its next request,
// and it is stopped before its worktree is removed.
func (m *Manager) stopRemoteAndWait(ctx context.Context, a model.AgentSession) bool {
	ctx = withoutWork(ctx)
	switch a.State {
	case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
	default:
		return true
	}
	wake, unsub := m.Subscribe(a.ID)
	defer unsub()
	stop := m.pushStop(a.ID)
	pl, err := m.sessionPlace(ctx, &a)
	if err != nil {
		slog.Warn("find the runner of an agent session", "session", a.ID, "err", err)
		return false
	}
	if a.RunnerID == "" || m.runnerAway(ctx, pl) {
		return true
	}
	hosts := RemoteHosts{pl.q}
	// A host that was killed says nothing, and it takes a minute of silence to
	// tell from here. Its runner knows at once. One that is starting may not be
	// listed yet.
	if a.State != model.AgentStarting {
		if live, err := hosts.Live(ctx); err == nil && !slices.Contains(live, a.ID) {
			return m.remoteHostEnded(ctx, a.ID, stop)
		}
	}
	if m.waitHostGone(ctx, a.ID, wake) {
		return true
	}
	// The host does not react, so the runner that started it ends it.
	if err := hosts.Stop(ctx, a.ID); err != nil {
		slog.Warn("stop the host of an agent session on its runner", "session", a.ID, "err", err)
		return offline(err)
	}
	return m.remoteHostEnded(ctx, a.ID, stop)
}

// remoteHostEnded records that the runner found no host of the session, or
// ended it: no host/exit event will come. stop is the ID of the stop command
// sent to that host, which must not reach the next one. A session in another
// state than idle is left to the caller, who ends it as a whole.
func (m *Manager) remoteHostEnded(ctx context.Context, sessionID, stop string) bool {
	if stop != "" {
		m.queue.Withdraw(sessionID, stop, "the agent host ended")
	}
	cur, err := m.st.GetAgentSession(ctx, sessionID)
	if errors.Is(err, store.ErrNotFound) {
		return true
	}
	if err == nil && cur.State == model.AgentIdle {
		stopped := model.AgentStopped
		if err = m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &stopped}); err == nil {
			m.callOffRewind(ctx, sessionID, false)
			m.Notify(sessionID)
		}
	}
	if err != nil {
		slog.Error("record the end of an agent host", "session", sessionID, "err", err)
		return false
	}
	return true
}
