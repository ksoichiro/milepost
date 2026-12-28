package agent

import (
	"context"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// inTurn reports whether a session state means a turn is in progress, which
// closing the task would cut off.
func inTurn(s model.AgentState) bool {
	return s == model.AgentStarting || s == model.AgentRunning || s == model.AgentRequiresAction
}

// CheckClose looks at a status change before it is made. It reports whether
// moving the task to status closes it (to a done or canceled category) while it
// still has unfinished sessions, which StartCloseCleanup then has to tidy. A
// session with a turn in progress would be cut off by that, so it is
// store.ErrConflict unless stop is set (close cleanup design 2.2). Anything
// this cannot judge, an unknown task or status for example, is left to the
// update itself to report.
func (m *Manager) CheckClose(ctx context.Context, id model.DisplayID, status string, stop bool) (bool, error) {
	if status == "" {
		return false, nil
	}
	d, err := m.st.GetTask(ctx, id)
	if err != nil || d.StatusCategory.IsFinished() {
		return false, nil
	}
	statuses, err := m.st.ListStatuses(ctx, d.Prefix)
	if err != nil {
		return false, nil
	}
	i := slices.IndexFunc(statuses, func(s model.Status) bool { return strings.EqualFold(s.Name, status) })
	if i < 0 || !statuses[i].Category.IsFinished() {
		return false, nil
	}
	live, turn := false, false
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		live = true
		turn = turn || inTurn(a.State)
	}
	if turn && !stop {
		return false, fmt.Errorf("%w: %s has an agent turn in progress. Closing the task stops the session and removes its worktree, so confirm with stop_sessions", store.ErrConflict, d.DisplayID)
	}
	return live, nil
}

// StartCloseCleanup finishes the unfinished sessions of a task that was just
// closed: it stops their hosts, removes their worktrees like Merge and finish
// does, and marks them finished, in a goroutine that holds the task lock and
// does not depend on ctx. The task keeps the status it has (close cleanup
// design 2.3). When a start or finish holds the lock, that operation decides
// the sessions and nothing is done here. When a turn began after CheckClose and
// stop is unset, nothing is cleaned up either: nobody confirmed cutting it off.
func (m *Manager) StartCloseCleanup(ctx context.Context, actor string, id model.DisplayID, stop bool) {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		slog.Warn("close cleanup: read task", "task", id, "err", err)
		return
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		slog.Warn("close cleanup skipped: an agent session is being started or finished", "task", d.DisplayID)
		return
	}
	bg := context.WithoutCancel(ctx)
	go func() {
		defer unlock()
		// The goroutine is out of net/http's reach, where a panic would end the
		// server.
		defer func() {
			if r := recover(); r != nil {
				slog.Error("close cleanup panicked", "task", d.DisplayID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		m.runCloseCleanup(bg, actor, id, stop)
	}()
}

func (m *Manager) runCloseCleanup(ctx context.Context, actor string, id model.DisplayID, stop bool) {
	// Read again under the lock: the task may have been reopened or finished.
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		slog.Error("close cleanup: read task", "task", id, "err", err)
		return
	}
	if !d.StatusCategory.IsFinished() {
		return
	}
	var open []model.AgentSession
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if inTurn(a.State) && !stop {
			// RecordAgentFinish finishes every session of the task, so one turn
			// nobody confirmed cutting off holds the whole cleanup back.
			slog.Warn("close cleanup skipped: a session has a turn in progress", "task", d.DisplayID, "session", a.ID)
			body := "Closed the task, but an agent turn is in progress, so its sessions and worktrees were left as they are. Use Merge and finish to tidy them."
			if _, err := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: body}); err != nil {
				slog.Error("close cleanup: record skip", "task", d.DisplayID, "err", err)
			}
			return
		}
		open = append(open, a)
	}
	if len(open) == 0 {
		return
	}
	var kept []string
	for _, a := range open {
		if m.finishSession(ctx, id, d, a, nil) {
			continue
		}
		if a.WorktreePath != "" {
			kept = append(kept, a.WorktreePath)
		}
	}
	comment := "Finished the agent sessions because the task was closed."
	if len(kept) > 0 {
		comment += " Worktrees kept (uncommitted changes, or the agent did not stop): `" + strings.Join(kept, "`, `") + "`."
	}
	comment += m.laterNote(ctx, open)
	// The stops can take a while. Keep whatever status the task has now, so a
	// reopen in the meantime is not undone.
	status := d.StatusName
	if cur, err := m.st.GetTask(ctx, id); err == nil {
		status = cur.StatusName
	}
	if _, err := m.st.RecordAgentFinish(ctx, actor, id, comment, status); err != nil {
		slog.Error("close cleanup: record finish", "task", d.DisplayID, "err", err)
		return
	}
	for _, a := range open {
		m.Notify(a.ID)
	}
	if len(kept) > 0 {
		m.st.NotifyAgent(model.AgentAttention{
			SessionID: open[len(open)-1].ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix,
			Title: d.Title, Badge: "worktree_kept", Reason: strings.Join(kept, ", "),
		})
	}
}

// DeleteTask tidies the unfinished sessions of a task and then deletes it. Like
// close cleanup it stops their hosts and removes their worktrees, but it runs
// before the response so the caller learns which worktrees were kept: the
// deleted task cannot carry a comment about them. The sessions' rows go with
// the task, so the worktree paths are read before the delete (close cleanup
// design 2.5). A turn in progress is never cut off: it is store.ErrConflict.
func (m *Manager) DeleteTask(ctx context.Context, actor string, id model.DisplayID) (model.DeleteTaskResult, error) {
	res := model.DeleteTaskResult{KeptWorktrees: []string{}}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return res, err
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return res, fmt.Errorf("%w: an agent session of %s is being started or finished", store.ErrConflict, d.DisplayID)
	}
	defer unlock()
	// Read again under the lock: a turn may have begun in between.
	if d, err = m.st.GetTask(ctx, id); err != nil {
		return res, err
	}
	// The store refuses a task with children. Say so before any worktree goes.
	if len(d.Children) > 0 {
		return res, fmt.Errorf("%w: task %s has %d child task(s)", store.ErrConflict, d.DisplayID, len(d.Children))
	}
	var open []model.AgentSession
	for _, a := range d.AgentSessions {
		if a.State == model.AgentFinished {
			continue
		}
		if inTurn(a.State) {
			return res, fmt.Errorf("%w: %s has an agent turn in progress. Stop the session first, then delete the task", store.ErrConflict, d.DisplayID)
		}
		open = append(open, a)
	}
	for _, a := range open {
		if m.finishSession(ctx, id, d, a, nil) {
			continue
		}
		if a.WorktreePath != "" {
			res.KeptWorktrees = append(res.KeptWorktrees, a.WorktreePath)
		}
	}
	if err := m.st.DeleteTask(ctx, actor, id); err != nil {
		return res, err
	}
	if len(res.KeptWorktrees) > 0 {
		slog.Warn("task deleted, worktrees kept", "task", d.DisplayID, "worktrees", res.KeptWorktrees)
		m.st.NotifyAgent(model.AgentAttention{
			SessionID: open[len(open)-1].ID, DisplayID: d.DisplayID, ProjectPrefix: id.Prefix,
			Title: d.Title, Badge: "worktree_kept", Reason: strings.Join(res.KeptWorktrees, ", "), Deleted: true,
		})
	}
	return res, nil
}
