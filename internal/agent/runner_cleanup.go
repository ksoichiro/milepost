package agent

import (
	"context"
	"log/slog"
	"slices"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// removeRemote removes a worktree on a Remote Runner that is no longer needed,
// now or once the runner is back. The row comes first, so a restart of the
// server does not lose the worktree.
func (m *Manager) removeRemote(ctx context.Context, c model.RunnerCleanup) {
	ctx = withoutWork(ctx)
	if err := m.st.AddRunnerCleanup(ctx, c); err != nil {
		slog.Error("record worktree to remove", "session", c.SessionID, "path", c.WorktreePath, "err", err)
		return
	}
	m.cleanRunners(ctx, func(o *model.RunnerCleanup) bool {
		return o.RunnerID == c.RunnerID && o.WorktreePath == c.WorktreePath
	})
}

// CleanRunners removes the worktrees whose runner is back.
func (m *Manager) CleanRunners(ctx context.Context) {
	m.cleanRunners(ctx, func(*model.RunnerCleanup) bool { return true })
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

func (m *Manager) cleanRunners(ctx context.Context, take func(*model.RunnerCleanup) bool) {
	open, err := m.st.OpenRunnerCleanups(ctx)
	if err != nil {
		slog.Error("list worktrees to remove", "err", err)
		return
	}
	for i := range open {
		if c := &open[i]; take(c) {
			m.cleanRunner(ctx, c)
		}
	}
}

// cleanRunner does one row. It stays open while the runner cannot be reached.
// A worktree the runner refuses to remove is left to the owner, with the
// reason in the row.
func (m *Manager) cleanRunner(ctx context.Context, c *model.RunnerCleanup) {
	pl := m.there(c.ProjectID, c.RunnerID, c.RepoPath)
	if m.runnerAway(ctx, pl) {
		return
	}
	note := ""
	if err := m.removeCleanup(ctx, pl, c); err != nil {
		if offline(err) || ctx.Err() != nil {
			return
		}
		slog.Warn("worktree on a runner was kept", "runner", c.RunnerID, "path", c.WorktreePath, "err", err)
		note = err.Error()
	}
	if err := m.st.CloseRunnerCleanup(ctx, c.ID, note); err != nil {
		slog.Error("record removed worktree", "path", c.WorktreePath, "err", err)
	}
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
	switch c.Step {
	case model.CleanupMerged:
		return pl.worktrees.RemoveMerged(ctx, c.RepoPath, c.WorktreePath, c.Branch, c.Target)
	case model.CleanupPRMerged:
		return pl.worktrees.RemovePRMerged(ctx, c.RepoPath, c.WorktreePath, c.Branch, c.Target)
	case model.CleanupForce:
		return pl.worktrees.RemoveForce(ctx, c.RepoPath, c.WorktreePath, c.Branch)
	}
	return pl.worktrees.Remove(ctx, c.RepoPath, c.WorktreePath, c.Branch, false)
}
