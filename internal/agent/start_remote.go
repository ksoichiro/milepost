package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// startPlan is what a start needs besides its session to go on after a restart
// of the server. The base is kept because a prerequisite may be merged
// meanwhile, and the runner's answers are found again by what was asked.
type startPlan struct {
	Base       *startBase `json:"base,omitempty"`
	ReleasedBy string     `json:"released_by,omitempty"`
}

// startAndWait is Start on a Remote Runner. The start goes on when ctx ends.
func (m *Manager) startAndWait(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, p *model.Project, pl *place, base *startBase, unlock func(), in StartInput) (*model.AgentSession, error) {
	ended := make(chan error, 1)
	acc, err := m.startInBackground(ctx, actor, id, d, p, pl, base, unlock, in, func(err error) { ended <- err })
	if err != nil {
		return nil, err
	}
	select {
	case err := <-ended:
		if err != nil {
			if !errors.Is(err, ErrStartFailed) {
				err = fmt.Errorf("%w: %w", ErrStartFailed, err)
			}
			return nil, err
		}
		return m.Session(context.WithoutCancel(ctx), acc.Session.ID)
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// takenPlace returns the session and its place after a runner has made the
// worktree wt. When that runner is the server's own machine, the rest of the
// start does not go through the queue.
func (m *Manager) takenPlace(ctx context.Context, a *model.AgentSession, pl *place, wt Worktree) (*model.AgentSession, *place, error) {
	cur, err := m.st.GetAgentSession(ctx, a.ID)
	if err != nil {
		return nil, nil, err
	}
	now, err := m.sessionPlace(ctx, cur)
	if err != nil {
		return nil, nil, err
	}
	if now.remote() {
		pl.repo = now.repo
		return cur, pl, nil
	}
	if !pl.q.settle() {
		m.removeWorktree(ctx, now, cur, wt)
		return nil, nil, errStartCanceled
	}
	if err := m.needSpawner(now); err != nil {
		m.removeWorktree(ctx, now, cur, wt)
		m.failBeforeWorktree(ctx, a.ID, err.Error())
		return nil, nil, err
	}
	return cur, now, nil
}

// startRecorded reports whether the comment of a start is on its task.
func (m *Manager) startRecorded(ctx context.Context, id model.DisplayID, sessionID string) bool {
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		slog.Warn("read the comments of a started task", "session", sessionID, "err", err)
		return false
	}
	return slices.ContainsFunc(d.Comments, func(c model.Comment) bool {
		return strings.Contains(c.Body, "agent session `"+sessionID+"`")
	})
}

// runnerAway reports whether the runner of a place cannot be reached now.
func (m *Manager) runnerAway(ctx context.Context, pl *place) bool {
	why, err := m.st.RunnerUnavailable(ctx, pl.q.projectID, pl.q.runner(), model.RunnerJobSessionLaunch)
	return err == nil && why != ""
}

// cancelStart undoes the start of a session on a Remote Runner whose agent has
// not begun. False means that the session has to be stopped in the usual way.
func (m *Manager) cancelStart(sessionID string) bool {
	m.mu.Lock()
	pl := m.provisioning[sessionID]
	m.mu.Unlock()
	if pl == nil || !pl.remote() || !pl.q.cancel() {
		return false
	}
	// What a runner has begun is left to end. The start looks at the flag then.
	if err := m.st.CancelWaitingRunnerJobs(context.Background(), remoteWorkPrefix+startWork(sessionID)+"/"); err != nil {
		slog.Error("cancel the runner jobs of a start", "session", sessionID, "err", err)
	}
	m.Notify(sessionID)
	return true
}

// discardStart leaves nothing of a canceled start.
func (m *Manager) discardStart(ctx context.Context, actor, sessionID string, job *model.AgentJob) {
	if _, err := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, errStartCanceled.Error()); err != nil {
		slog.Error("complete agent job", "job", job.ID, "err", err)
	}
	if err := m.st.DiscardStart(ctx, actor, sessionID); err != nil {
		slog.Error("discard canceled start", "session", sessionID, "err", err)
		m.failBeforeWorktree(ctx, sessionID, errStartCanceled.Error())
		return
	}
	m.forgetSession(sessionID)
	m.Notify(sessionID)
}

// ResumeWork goes on with the work on Remote Runners that a restart of the
// server cut off. Every step is asked for again in the same order, and a step
// a runner has already done is answered from the queue. Call it once, before
// requests are served.
func (m *Manager) ResumeWork(ctx context.Context) error {
	jobs, err := m.st.PlannedAgentJobs(ctx)
	if err != nil {
		return err
	}
	for i := range jobs {
		job := &jobs[i]
		var err error
		switch job.Kind {
		case model.AgentJobStart:
			err = m.resumeStart(ctx, job)
		case model.AgentJobFinish, model.AgentJobMerge:
			err = m.resumeFinish(ctx, job)
		default:
			err = fmt.Errorf("a job of kind %s cannot go on", job.Kind)
		}
		if err != nil {
			slog.Error("go on with the work of an agent job", "job", job.ID, "err", err)
			if _, err := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, err.Error()); err != nil {
				return err
			}
		}
	}
	return nil
}

func (m *Manager) resumeStart(ctx context.Context, job *model.AgentJob) error {
	var plan startPlan
	if err := json.Unmarshal(job.Plan, &plan); err != nil {
		return fmt.Errorf("read start plan: %w", err)
	}
	a, err := m.st.GetAgentSession(ctx, job.SessionID)
	if err != nil {
		return err
	}
	if a.State != model.AgentStarting && a.State != model.AgentRunning && a.State != model.AgentRequiresAction && a.State != model.AgentIdle {
		return fmt.Errorf("%w: %s", ErrStartFailed, a.StateDetail)
	}
	id, err := model.ParseDisplayID(job.DisplayID)
	if err != nil {
		return err
	}
	d, err := m.st.GetTask(ctx, id)
	if err != nil {
		return err
	}
	p, err := m.st.GetProject(ctx, id.Prefix)
	if err != nil {
		return err
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return fmt.Errorf("%w: an agent session is already being started on %s", store.ErrConflict, job.DisplayID)
	}
	in := StartInput{Backend: a.Backend, Model: a.Model, Effort: a.Effort, PermissionMode: a.PermissionMode,
		Trigger: a.Trigger, ReleasedBy: plan.ReleasedBy}
	pl := m.there(p.ID, "", "")
	pl.q.tool = a.Backend
	m.setProvisioning(a.ID, pl)
	bg := context.WithoutCancel(ctx)
	go func() {
		defer unlock()
		defer m.setProvisioning(a.ID, nil)
		_ = m.runStartJob(bg, job.Actor, id, job.DisplayID, in, plan.Base, p, pl, a, job, true)
	}()
	return nil
}

// chatRunner returns the runner a new chat of a project runs on. The owner
// waits for the answer, so a chat does not wait for a runner.
func (m *Manager) chatRunner(ctx context.Context, p *model.Project, tool string) (string, error) {
	if !m.cfg.RemoteSessions {
		return model.LocalRunnerID, nil
	}
	c, err := m.st.ChooseRunner(ctx, p.ID, tool, model.RunnerJobSessionLaunch)
	switch {
	case err != nil:
		return "", err
	case !c.Queued:
		return model.LocalRunnerID, nil
	case c.RunnerID == "":
		return "", fmt.Errorf("%w: %s", store.ErrInvalid, c.Reason)
	case !c.Online:
		return "", fmt.Errorf("%w: runner %s is offline", store.ErrUnavailable, c.Name)
	}
	return c.RunnerID, nil
}
