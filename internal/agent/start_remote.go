package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// startPlan is what a start needs besides its session to go on after a restart
// of the server. The base is kept because a prerequisite may be merged
// meanwhile, and the runner's answers are found again by what was asked.
type startPlan struct {
	Base       *startBase `json:"base,omitempty"`
	ReleasedBy string     `json:"released_by,omitempty"`
	// Runner is the ID of the runner the owner chose.
	Runner string `json:"runner,omitempty"`
}

// remoteStartWait is how long a start on a Remote Runner is waited for. It is
// longer than a start takes while the runner is there.
const remoteStartWait = 90 * time.Second

// startWaiter is a caller of Start that waits for a start on a Remote Runner.
type startWaiter struct {
	ended chan error

	mu           sync.Mutex
	left, failed bool
}

// tells reports whether the caller tells the owner why the start failed. If
// not, the start has to.
func (w *startWaiter) tells() bool {
	if w == nil {
		return false
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.failed = !w.left
	return w.failed
}

// leave ends the waiting, unless the caller is about to hear of a failure.
func (w *startWaiter) leave() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.left = !w.failed
	return w.left
}

// startAndWait is Start on a Remote Runner. The start itself goes on when the
// caller leaves. When the runner goes away meanwhile the caller gets the session
// as it is, still starting, because that can take until the next day.
func (m *Manager) startAndWait(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, p *model.Project, pl *place, base *startBase, unlock func(), in StartInput) (*model.AgentSession, error) {
	w := &startWaiter{ended: make(chan error, 1)}
	acc, err := m.startInBackground(ctx, actor, id, d, p, pl, base, unlock, in, w)
	if err != nil {
		return nil, err
	}
	wait := time.NewTimer(cmp.Or(m.cfg.RemoteStartWait, remoteStartWait))
	defer wait.Stop()
	select {
	case err = <-w.ended:
	case <-ctx.Done():
		if w.leave() {
			return nil, ctx.Err()
		}
		err = <-w.ended
	case <-wait.C:
		if !w.leave() {
			err = <-w.ended
		}
	}
	if err != nil {
		if !errors.Is(err, ErrStartFailed) {
			err = fmt.Errorf("%w: %w", ErrStartFailed, err)
		}
		return nil, err
	}
	return m.Session(context.WithoutCancel(ctx), acc.Session.ID)
}

// StartPlace says where a new session of a task would start.
type StartPlace struct {
	// Remote is false when the server starts it itself, without the queue.
	Remote   bool
	RunnerID string
	// Away says why no runner would take the start now, or why the server
	// cannot do it itself.
	Away string
}

// StartPlace returns where a session of the task with this backend would start
// now.
func (m *Manager) StartPlace(ctx context.Context, id model.DisplayID, backend string) (StartPlace, error) {
	return m.startPlaceOn(ctx, id, backend, "")
}

// startPlaceOn is StartPlace for a start on a runner the owner may have named.
// It is store.ErrInvalid when that one cannot be used any more.
func (m *Manager) startPlaceOn(ctx context.Context, id model.DisplayID, backend, runner string) (StartPlace, error) {
	if !m.cfg.RemoteSessions {
		return StartPlace{RunnerID: model.LocalRunnerID}, nil
	}
	p, err := m.st.GetProject(ctx, id.Prefix)
	if err != nil {
		return StartPlace{}, err
	}
	var c model.RunnerChoice
	if runner == "" {
		c, err = m.st.ChooseRunner(ctx, p.ID, backend, model.RunnerJobWorktreeCreate)
	} else {
		c, err = m.st.ChooseNamedRunner(ctx, p.ID, runner, backend, model.RunnerJobWorktreeCreate)
	}
	if err != nil {
		return StartPlace{}, err
	}
	if !c.Queued {
		return StartPlace{RunnerID: model.LocalRunnerID, Away: m.localReason()}, nil
	}
	out := StartPlace{Remote: true, RunnerID: c.RunnerID}
	if !c.Online {
		out.Away = cmp.Or(c.Reason, "no runner of the project is online")
	}
	return out, nil
}

// ResumePlace returns where a session would go on, or start again. RunnerID is
// empty when that cannot be told. The resume is then tried and says why.
func (m *Manager) ResumePlace(ctx context.Context, c model.AgentResumeCandidate) StartPlace {
	if !m.cfg.RemoteSessions {
		return StartPlace{RunnerID: model.LocalRunnerID}
	}
	a, err := m.st.GetAgentSession(ctx, c.SessionID)
	if err != nil {
		slog.Error("look at the machine of a due resume", "session", c.SessionID, "err", err)
		return StartPlace{}
	}
	if c.Restart {
		in, err := m.st.AgentRestartInput(ctx, c.SessionID)
		if err != nil {
			slog.Error("read the start of a due resume", "session", c.SessionID, "err", err)
			return StartPlace{}
		}
		// A chosen runner that cannot be used any more is not waited for: the
		// restart fails and tells the owner why.
		pl, err := m.startPlaceOn(ctx, c.Task, a.Backend, in.Runner)
		if err != nil {
			return StartPlace{}
		}
		return pl
	}
	if a.RunnerID == model.LocalRunnerID {
		return StartPlace{RunnerID: a.RunnerID, Away: m.localReason()}
	}
	out := StartPlace{Remote: true, RunnerID: a.RunnerID}
	if m.runnerAway(ctx, m.there(a.ProjectID, a.RunnerID, "")) {
		out.Away = "the runner is not online"
	}
	return out
}

// PRClient is what a watcher asks about a pull request.
type PRClient interface {
	PRChecker
	PRRerunner
}

// TaskPRClient returns the gh of the task's project when that is on a Remote
// Runner, and nil when it is the server's own. The error is
// store.ErrUnavailable while no runner can be asked.
func (m *Manager) TaskPRClient(ctx context.Context, taskID string) (PRClient, error) {
	if !m.cfg.RemoteSessions {
		return nil, nil
	}
	projectID, err := m.st.TaskProjectID(ctx, taskID)
	if err != nil {
		return nil, err
	}
	c, err := m.st.ChooseRunner(ctx, projectID, "", model.RunnerJobGHReadCheck)
	if err != nil || !c.Queued {
		return nil, err
	}
	if !c.Online {
		return nil, fmt.Errorf("%w: %s", store.ErrUnavailable, cmp.Or(c.Reason, "no runner of the project is online"))
	}
	return RemoteGitHub{&remoteCalls{st: m.st, projectID: projectID, wait: m.cfg.RemoteWait}}, nil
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
		return nil, nil, ErrStartCanceled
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
	if _, err := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, ErrStartCanceled.Error()); err != nil {
		slog.Error("complete agent job", "job", job.ID, "err", err)
	}
	if err := m.st.DiscardStart(ctx, actor, sessionID); err != nil {
		slog.Error("discard canceled start", "session", sessionID, "err", err)
		m.failBeforeWorktree(ctx, sessionID, ErrStartCanceled.Error())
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
	pl := m.there(p.ID, plan.Runner, "")
	pl.q.tool = a.Backend
	m.setProvisioning(a.ID, pl)
	bg := context.WithoutCancel(ctx)
	go func() {
		defer unlock()
		defer m.setProvisioning(a.ID, nil)
		_ = m.runStartJob(bg, job.Actor, id, job.DisplayID, in, plan.Base, p, pl, a, job, true, nil)
	}()
	return nil
}

// chatRunner returns the runner a new chat of a project runs on, or by the
// default list one that belongs to no project (p is nil). A project with
// neither a runner list nor a repository, such as the inbox, follows the default
// list too: nothing ties its chats to the server. The owner waits for the
// answer, so a chat does not wait for a runner.
func (m *Manager) chatRunner(ctx context.Context, p *model.Project, tool string) (string, error) {
	if !m.cfg.RemoteSessions {
		return model.LocalRunnerID, nil
	}
	projectID := ""
	if p != nil {
		projectID = p.ID
	}
	c, err := m.st.ChooseRunner(ctx, projectID, tool, model.RunnerJobSessionLaunch)
	if err == nil && !c.Queued && p != nil && (p.RepoPath == nil || *p.RepoPath == "") {
		c, err = m.st.ChooseRunner(ctx, "", tool, model.RunnerJobSessionLaunch)
	}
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
