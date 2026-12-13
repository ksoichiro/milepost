package agent

import (
	"context"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// AbandonStart undoes an auto started session that hit the usage limit on its
// first turn, so that nothing is left of it: the host stops, the worktree and
// branch are force-removed, and the session, its branch record and its start
// comment are deleted while the task goes back to the status it had. The
// scheduler then starts the task again on another backend. Anything but an
// auto started task session is store.ErrInvalid. When the host does not stop
// or the worktree cannot be removed nothing is deleted, so the owner still
// sees the session and its files.
func (m *Manager) AbandonStart(ctx context.Context, actor, sessionID string) error {
	release, err := m.lockResume(ctx, sessionID)
	if err != nil {
		return err
	}
	defer release()
	a, err := m.st.GetAgentSession(ctx, sessionID)
	if err != nil {
		return err
	}
	if a.Kind == model.AgentKindChat || a.Trigger != model.AgentTriggerSchedule {
		return fmt.Errorf("%w: agent session %s was not auto started", store.ErrInvalid, sessionID)
	}
	// A writer left running would put files back into the tree being removed.
	if !m.stopAndWait(ctx, *a) {
		return fmt.Errorf("%w: the agent of session %s did not stop", store.ErrConflict, sessionID)
	}
	if a.WorktreePath != "" {
		repo, err := m.st.AgentSessionRepo(ctx, sessionID)
		if err != nil || repo == "" {
			return fmt.Errorf("find repository of agent session %s: %w", sessionID, err)
		}
		if err := m.checkRepoPath(repo); err != nil {
			return err
		}
		if err := m.cfg.Worktrees.RemoveForce(ctx, repo, a.WorktreePath, a.Branch); err != nil {
			return fmt.Errorf("remove worktree of agent session %s: %w", sessionID, err)
		}
	}
	if err := m.st.DiscardAutoStart(ctx, actor, sessionID); err != nil {
		return err
	}
	m.forgetSession(sessionID)
	m.Notify(sessionID)
	return nil
}
