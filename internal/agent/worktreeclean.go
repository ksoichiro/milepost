package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// DefaultWorktreeCleanAfter is how long a stopped or failed session's
// worktree is left alone before its ignored files go. The wait spares the
// owner a rebuild on every Continue of a back and forth conversation.
const DefaultWorktreeCleanAfter = time.Hour

// CleanStoppedWorktrees removes the ignored files (caches, build output) from
// the worktrees of task sessions that have been stopped or failed for
// WorktreeCleanAfter. The worktree, its branch and every tracked or
// unignored file stay, so Changes, the file viewer and Continue work as
// before. Ignored files are lost anyway when the task is finished.
func (m *Manager) CleanStoppedWorktrees(ctx context.Context) error {
	after := m.cfg.WorktreeCleanAfter
	if after <= 0 {
		after = DefaultWorktreeCleanAfter
	}
	sessions, err := m.st.StoppedWorktreeSessions(ctx)
	if err != nil {
		return err
	}
	m.pruneCleaned(sessions)
	cutoff := time.Now().Add(-after)
	for i := range sessions {
		a := &sessions[i]
		if a.UpdatedAt.After(cutoff) || m.worktreeCleaned(a) {
			continue
		}
		m.cleanWorktree(ctx, a, cutoff)
	}
	return nil
}

// localFilesOf returns the session's repository and local files setting.
// ok is false when either cannot be read.
func (m *Manager) localFilesOf(ctx context.Context, sessionID string) (repo string, files []string, ok bool) {
	repo, err := m.st.AgentSessionRepo(ctx, sessionID)
	if err != nil || repo == "" {
		return "", nil, false
	}
	files, err = m.st.AgentSessionLocalFiles(ctx, sessionID)
	if err != nil {
		slog.Error("read local files setting", "session", sessionID, "err", err)
		return "", nil, false
	}
	return repo, files, true
}

// worktreeCleanTimeout bounds one cleanup, during which a Continue of the
// session waits.
const worktreeCleanTimeout = 5 * time.Minute

// pruneCleaned forgets the sessions that are no longer listed.
func (m *Manager) pruneCleaned(listed []model.AgentSession) {
	ids := make(map[string]struct{}, len(listed))
	for i := range listed {
		ids[listed[i].ID] = struct{}{}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for id := range m.cleaned {
		if _, ok := ids[id]; !ok {
			delete(m.cleaned, id)
		}
	}
}

func (m *Manager) worktreeCleaned(a *model.AgentSession) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	at, ok := m.cleaned[a.ID]
	return ok && at.Equal(a.UpdatedAt)
}

func (m *Manager) cleanWorktree(ctx context.Context, listed *model.AgentSession, cutoff time.Time) {
	// The same claims as a finish or a Continue, so no host starts in the tree
	// while it is cleaned. A busy task is left to the next sweep.
	if listed.TaskID == nil {
		return
	}
	taskID := *listed.TaskID
	unlock, ok := m.lockStart(taskID)
	if !ok {
		return
	}
	defer unlock()
	if !m.am.take(taskID) {
		return
	}
	defer m.am.release(taskID)
	release, err := m.lockResume(ctx, listed.ID)
	if err != nil {
		return
	}
	defer release()
	// Read again under the claim: it may have been resumed or finished while
	// this waited.
	a, err := m.st.GetAgentSession(ctx, listed.ID)
	if err != nil {
		return
	}
	if a.UpdatedAt.After(cutoff) || (a.State != model.AgentStopped && a.State != model.AgentFailed) || a.WorktreePath == "" ||
		!m.hostGone(a, time.Now()) || m.hostAlive(a.ID) || m.isProvisioning(a.ID) {
		return
	}
	pl, err := m.sessionPlace(ctx, a)
	if err != nil {
		return
	}
	if st, err := pl.worktrees.Check(ctx, a.WorktreePath); err != nil || !st.Dir {
		return
	}
	// A large tree can take a while, and the claims above are held meanwhile.
	cctx, cancel := context.WithTimeout(ctx, worktreeCleanTimeout)
	defer cancel()
	repo, files, copyBack := m.localFilesOf(ctx, a.ID)
	// Without the setting the clean could delete local files for good.
	if !copyBack {
		return
	}
	freed, found, err := pl.worktrees.CleanIgnored(cctx, a.WorktreePath, files)
	// Remembered even when nothing was there or the clean failed, so the tree
	// is not walked again every sweep until the session changes.
	m.mu.Lock()
	m.cleaned[a.ID] = a.UpdatedAt
	m.mu.Unlock()
	// A clean that failed or timed out may have removed some local files
	// already, so they are copied back whenever one ran. Continue reuses this
	// worktree as is. Existing files are never overwritten.
	if found {
		m.appendWarnings(ctx, a.ID, pl.worktrees.CopyLocalFiles(ctx, repo, a.WorktreePath, files))
	}
	if err != nil {
		if ctx.Err() == nil {
			slog.Warn("clean ignored files of worktree", "session", a.ID, "err", err)
		}
		return
	}
	if !found {
		return
	}
	payload, _ := json.Marshal(map[string]any{
		"worktree":    a.WorktreePath,
		"freed_bytes": freed,
		"message":     fmt.Sprintf("Removed ignored files from the worktree to free %s. Your commits and other files are kept, and local files were copied in again.", humanBytes(freed)),
	})
	if err := m.st.AppendHostEvent(ctx, a.ID, "host/worktree_cleaned", payload, m.spoolMaxSeq(a.ID)); err != nil {
		slog.Error("record worktree cleanup", "session", a.ID, "err", err)
		return
	}
	m.Notify(a.ID)
}

func humanBytes(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// RunWorktreeCleaner cleans now and then every interval until ctx ends.
func (m *Manager) RunWorktreeCleaner(ctx context.Context, every time.Duration) {
	clean := func() {
		if err := m.CleanStoppedWorktrees(ctx); err != nil && ctx.Err() == nil {
			slog.Error("clean stopped worktrees", "err", err)
		}
	}
	clean()
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			clean()
		}
	}
}
