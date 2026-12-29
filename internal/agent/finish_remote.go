package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime/debug"
	"slices"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// finishPlan is what a finish or a merge needs besides its job to go on after a
// restart of the server. The checks before the first merge are not made again:
// a pull request this job has merged would not pass them.
type finishPlan struct {
	ToMerge []string `json:"to_merge,omitempty"`
	Merged  []string `json:"merged,omitempty"`
	Status  string   `json:"status,omitempty"`
	Method  string   `json:"method,omitempty"`
	// Tips are the expected tips of an auto-merge.
	Tips map[string]string `json:"tips,omitempty"`
	// Records are set for an auto-merge, for the comment after it.
	Records []autoMergeRecord `json:"records,omitempty"`
	// Closed is the record comment of an automatic close.
	Closed string `json:"closed,omitempty"`
}

// The comments that end a finish, a merge, an auto-merge and an automatic close,
// and the one about a worktree that could not be removed later, begin with these.
const (
	finishedComment   = "Finished with agent sessions"
	mergedComment     = "Merged "
	autoMergedComment = "Auto-merged at "
	closedComment     = "Closed automatically"
	keptComment       = "Kept the worktree on its runner: "
)

// planFinish makes the calls under the returned context part of the work of the
// job, when the project's repository is on Remote Runners. It fails the job
// when it returns an error.
func (m *Manager) planFinish(ctx context.Context, d *model.TaskDetail, job *model.AgentJob, plan finishPlan) (context.Context, error) {
	pl, _, err := m.taskSource(ctx, d)
	if err == nil && pl.remote() {
		plan.Tips, _ = ctx.Value(expectedTipsKey{}).(map[string]string)
		if err = m.st.SaveAgentJobPlan(ctx, job.ID, plan); err == nil {
			return withWork(ctx, finishWork(job.ID)), nil
		}
	}
	if err != nil {
		if _, cerr := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, err.Error()); cerr != nil {
			slog.Error("complete agent job", "job", job.ID, "task", d.DisplayID, "err", cerr)
		}
		return ctx, err
	}
	return ctx, nil
}

// mergeRemote is the running part of Merge for a project on Remote Runners. A
// job stands for it, because the merge waits for a runner and goes on when the
// request or the server ends. It takes over unlock.
func (m *Manager) mergeRemote(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, plan finishPlan, unlock func()) (*MergeResult, error) {
	bg := context.WithoutCancel(ctx)
	job, err := m.st.CreateAgentJob(bg, actor, id, model.AgentJobMerge, append(slices.Clone(plan.Merged), plan.ToMerge...), "")
	if err != nil {
		unlock()
		return nil, err
	}
	if bg, err = m.planFinish(bg, d, job, plan); err != nil {
		unlock()
		return nil, err
	}
	type outcome struct {
		res *MergeResult
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		defer unlock()
		res, err := m.runMergeJob(bg, actor, id, d, plan, job, func() bool { return ctx.Err() != nil })
		done <- outcome{res, err}
	}()
	select {
	case o := <-done:
		return o.res, o.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// runMergeJob merges and completes job with the outcome. A failure that no
// request reports any more, which gone tells, is written on the task.
func (m *Manager) runMergeJob(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, plan finishPlan, job *model.AgentJob, gone func() bool) (res *MergeResult, err error) {
	defer func() {
		if r := recover(); r != nil {
			slog.Error("merge job panicked", "job", job.ID, "panic", r, "stack", string(debug.Stack()))
			res, err = nil, fmt.Errorf("merge panicked: %v", r)
		}
		m.endMergeJob(withoutWork(ctx), actor, id, job, res, err, gone())
	}()
	return m.runMerge(ctx, actor, id, d, plan.ToMerge, plan.Merged, plan.Method)
}

func (m *Manager) endMergeJob(ctx context.Context, actor string, id model.DisplayID, job *model.AgentJob, res *MergeResult, err error, tell bool) {
	var merged []string
	reason := ""
	if err != nil {
		merged, reason = mergedBefore(err), err.Error()
		if tell {
			if _, cerr := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: "Merge failed: " + reason}); cerr != nil {
				slog.Error("record merge failure", "job", job.ID, "err", cerr)
			}
		}
	} else {
		merged = res.Merged
	}
	m.endJob(ctx, job, merged, nil, reason)
}

// endJob completes a job of a finish or a merge, releases its runner jobs and
// tells the clients.
func (m *Manager) endJob(ctx context.Context, job *model.AgentJob, merged, kept []string, reason string) {
	defer m.releaseWork(ctx, finishWork(job.ID))
	completed, err := m.st.CompleteAgentJob(ctx, job.ID, merged, kept, reason)
	if err != nil {
		slog.Error("complete agent job", "job", job.ID, "task", job.DisplayID, "err", err)
		return
	}
	m.callFinishHook(*completed)
}

func (m *Manager) callFinishHook(job model.AgentJob) {
	m.mu.Lock()
	hook := m.finishHook
	m.mu.Unlock()
	if hook != nil {
		hook(job)
	}
}

// resumeFinish goes on with a finish, an auto-merge or a merge. What the job
// has merged is answered from the queue, and sessions that are finished are
// left out like in any finish.
func (m *Manager) resumeFinish(ctx context.Context, job *model.AgentJob) error {
	var plan finishPlan
	if err := json.Unmarshal(job.Plan, &plan); err != nil {
		return fmt.Errorf("read finish plan: %w", err)
	}
	id, err := model.ParseDisplayID(job.DisplayID)
	if err != nil {
		return err
	}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return err
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return fmt.Errorf("%w: an agent session is being started or finished on %s", store.ErrConflict, job.DisplayID)
	}
	// The comment that ends the job was written before the server ended.
	written := func(start string) bool {
		return slices.ContainsFunc(d.Comments, func(c model.Comment) bool {
			return !c.CreatedAt.Before(job.CreatedAt) && c.Actor == job.Actor && strings.HasPrefix(c.Body, start)
		})
	}
	bg := withWork(withExpectedTips(context.WithoutCancel(ctx), plan.Tips), finishWork(job.ID))
	all := append(slices.Clone(plan.Merged), plan.ToMerge...)
	go func() {
		defer unlock()
		defer func() {
			if r := recover(); r != nil {
				slog.Error("resumed job panicked", "job", job.ID, "panic", r, "stack", string(debug.Stack()))
			}
		}()
		switch {
		case job.Kind == model.AgentJobMerge && written(mergedComment):
			m.endJob(withoutWork(bg), job, all, nil, "")
		case job.Kind == model.AgentJobMerge:
			_, _ = m.runMergeJob(bg, job.Actor, id, d, plan, job, func() bool { return true })
		case written(finishedComment):
			m.endJob(withoutWork(bg), job, all, nil, "")
			if len(plan.Records) > 0 && !written(autoMergedComment) {
				_ = m.recordAutoMerge(withoutWork(bg), id, d, plan.Method, plan.Records)
			}
			if plan.Closed != "" && !written(closedComment) {
				_ = m.recordAutoClose(withoutWork(bg), id, plan.Closed)
			}
		case len(plan.Records) > 0:
			if _, err := m.runAutoMerge(bg, id, d, plan, job); err != nil {
				slog.Error("go on with an auto-merge", "job", job.ID, "err", err)
			}
		case plan.Closed != "":
			if _, err := m.runAutoClose(bg, id, d, plan.Closed, job); err != nil {
				slog.Error("go on with an automatic close", "job", job.ID, "err", err)
			}
		default:
			_, _ = m.runFinishJob(bg, job.Actor, id, d, plan.ToMerge, plan.Merged, plan.Status, plan.Method, job)
		}
	}()
	return nil
}

// forceRemove removes the worktree and the branch of a session that is undone.
func (m *Manager) forceRemove(ctx context.Context, pl *place, a *model.AgentSession) error {
	c := model.RunnerCleanup{RunnerID: a.RunnerID, ProjectID: a.ProjectID, SessionID: a.ID, RepoPath: pl.repo,
		WorktreePath: a.WorktreePath, Branch: a.Branch, Step: model.CleanupForce, Reason: "The automatic start was undone"}
	if !pl.remote() {
		return removeByStep(ctx, pl, &c)
	}
	if !m.removeRemote(ctx, c) {
		return fmt.Errorf("the runner did not remove %s", a.WorktreePath)
	}
	return nil
}
