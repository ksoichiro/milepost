package agent

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/signin"
	"github.com/ksoichiro/milepost/internal/store"
)

// lockStart marks a start on taskID as in flight, so a double click or two
// devices cannot start two sessions at once.
func (m *Manager) lockStart(taskID string) (unlock func(), ok bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, busy := m.starting[taskID]; busy {
		return nil, false
	}
	m.starting[taskID] = struct{}{}
	return func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		delete(m.starting, taskID)
	}, true
}

// checkBackendChoices checks the backend and, for Codex, its Model, Effort and
// Mode. Claude's Model and Effort are passed through to claude as before, only
// its permission mode is checked.
func checkBackendChoices(in StartInput) error {
	backend, err := model.NormalizeAgentBackend(in.Backend)
	if err != nil {
		return err
	}
	if backend != model.AgentBackendCodex {
		if in.PermissionMode != "" && !slices.Contains(PermissionModes, in.PermissionMode) {
			return fmt.Errorf("permission_mode must be one of %s", strings.Join(PermissionModes, ", "))
		}
		return nil
	}
	c := model.AgentChoicesFor(backend)
	for _, f := range []struct {
		name, v string
		choices []string
	}{{"model", in.Model, c.Models}, {"effort", in.Effort, c.Efforts}, {"permission_mode", in.PermissionMode, c.Modes}} {
		if f.v != "" && !slices.Contains(f.choices, f.v) {
			return fmt.Errorf("%s must be one of %s for codex", f.name, strings.Join(f.choices, ", "))
		}
	}
	return nil
}

// prepareStart is the checking part of Start: everything that is rejected
// before any side effect. On success the caller holds the task lock and must
// call unlock.
func (m *Manager) prepareStart(ctx context.Context, id model.DisplayID, in StartInput) (d *model.TaskDetail, p *model.Project, pl *place, base *startBase, unlock func(), err error) {
	if strings.TrimSpace(in.Prompt) == "" {
		return nil, nil, nil, nil, nil, fmt.Errorf("%w: prompt must not be blank", store.ErrInvalid)
	}
	if err := checkBackendChoices(in); err != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("%w: %v", store.ErrInvalid, err)
	}
	d, p, err = m.st.AgentStartableTask(ctx, id)
	if err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if _, err = m.checkPendingImages(d.ProjectID, in.ImageIDs); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if pl, err = m.startPlace(ctx, p, cmp.Or(in.Backend, model.AgentBackendClaude), in.Runner); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if !pl.remote() {
		if err = m.ensureCheckout(ctx, p); err != nil {
			return nil, nil, nil, nil, nil, err
		}
	}
	if err = m.checkPlace(pl); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	if base, err = m.resolveBase(ctx, d, in); err != nil {
		return nil, nil, nil, nil, nil, err
	}
	// The path was checked when it was saved, but the directory may have
	// moved since. This is a filesystem fact, not a store rule. A runner finds
	// it out when it makes the worktree.
	if !pl.remote() && pl.repos.CheckDir(ctx, pl.repo) != nil {
		return nil, nil, nil, nil, nil, fmt.Errorf("%w: repository path %s is not a directory on the server", store.ErrInvalid, pl.repo)
	}
	unlock, ok := m.lockStart(d.ID)
	if !ok {
		return nil, nil, nil, nil, nil, fmt.Errorf("%w: an agent session is already being started on %s", store.ErrConflict, d.DisplayID)
	}
	// CreateAgentSession enforces this too, but only after a worktree exists.
	for _, other := range d.AgentSessions {
		switch other.State {
		case model.AgentStarting, model.AgentRunning, model.AgentRequiresAction, model.AgentIdle:
			unlock()
			return nil, nil, nil, nil, nil, fmt.Errorf("%w: task %s already has a live agent session", store.ErrConflict, d.DisplayID)
		}
	}
	if err := m.needSpawner(pl); err != nil {
		unlock()
		return nil, nil, nil, nil, nil, err
	}
	return d, p, pl, base, unlock, nil
}

// resolveBase decides where the session's branch is cut from (design 2.2 to
// 2.4 of task dependencies). nil means origin/HEAD.
func (m *Manager) resolveBase(ctx context.Context, d *model.TaskDetail, in StartInput) (*startBase, error) {
	id, err := model.ParseDisplayID(d.DisplayID)
	if err != nil {
		return nil, err
	}
	pres, err := m.st.Prerequisites(ctx, id)
	if err != nil {
		return nil, err
	}
	if in.BaseBranch != "" {
		for _, pre := range pres {
			pd, err := m.st.GetTask(ctx, mustParse(pre.DisplayID))
			if err != nil {
				return nil, err
			}
			for _, b := range pd.Branches {
				if b.Branch == in.BaseBranch {
					return &startBase{Base{Branch: b.Branch, SHA: b.HeadSHA}, pre.DisplayID}, nil
				}
			}
		}
		return nil, fmt.Errorf("%w: base_branch %q is not a recorded branch of a prerequisite of %s", store.ErrInvalid, in.BaseBranch, d.DisplayID)
	}
	if in.Trigger != model.AgentTriggerSchedule {
		return nil, nil
	}
	var open []model.Prerequisite
	for _, pre := range pres {
		if pre.Open() {
			open = append(open, pre)
		}
	}
	switch {
	case len(open) == 0:
		return nil, nil
	case len(open) > 1 || open[0].Branch == "":
		// The candidate list leaves such a task out; a prerequisite changed
		// between listing and starting.
		return nil, fmt.Errorf("%w: a prerequisite of %s has no branch to start from yet", store.ErrConflict, d.DisplayID)
	}
	return &startBase{Base{Branch: open[0].Branch, SHA: open[0].HeadSHA}, open[0].DisplayID}, nil
}

func mustParse(s string) model.DisplayID {
	id, _ := model.ParseDisplayID(s)
	return id
}

// Start makes a worktree for the task, records a session, starts its host and
// waits for claude's system/init (design 4.7). A host that does not get there
// leaves a failed session, no worktree, and ErrStartFailed with the reason.
// The auto start scheduler uses it because it needs the outcome; the API uses
// StartAsync.
func (m *Manager) Start(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*model.AgentSession, error) {
	d, p, pl, base, unlock, err := m.prepareStart(ctx, id, in)
	if err != nil {
		return nil, err
	}
	if pl.remote() {
		return m.startAndWait(ctx, actor, id, d, p, pl, base, unlock, in)
	}
	defer unlock()

	wt, initWarnings, err := m.createWorktree(ctx, pl, d.DisplayID, base, p)
	if err != nil {
		return nil, fmt.Errorf("%w: create worktree: %v", ErrStartFailed, err)
	}
	// From here on a client disconnect must not leave a half-started session.
	bg := context.WithoutCancel(ctx)
	warnings := append(initWarnings, pl.worktrees.CopyLocalFiles(bg, pl.repo, wt.Path, p.AgentLocalFiles)...)
	a, err := m.st.CreateAgentSession(ctx, actor, id, model.NewAgentSession{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend), WorktreePath: wt.Path, Branch: wt.Branch, BaseCommit: wt.BaseCommit,
		Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode, Prompt: in.Prompt,
		PromptImages: uniqueIDs(in.ImageIDs), Trigger: in.Trigger, ChosenRunnerID: pl.chosen, WithinRunnerLimit: in.WithinRunnerLimit})
	if err != nil {
		m.removeWorktree(bg, pl, nil, wt)
		return nil, err
	}
	if err := m.adoptPendingImages(p.ID, a.ID, in.ImageIDs); err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		m.removeWorktree(bg, pl, a, wt)
		return nil, err
	}
	if err := m.bringUp(ctx, actor, id, d.DisplayID, in, base, a, pl, wt, warnings, false); err != nil {
		return nil, err
	}
	return m.Session(bg, a.ID)
}

// createWorktree makes the worktree of a new session. A repository without
// commits (a fresh git init, or a clone of an empty remote) gets an initial
// commit first, because a worktree needs a commit to start from. A session
// that starts from a prerequisite's branch has commits already. The warning
// tells the owner the commit was made.
func (m *Manager) createWorktree(ctx context.Context, pl *place, task string, base *startBase, p *model.Project) (Worktree, []string, error) {
	var warnings []string
	if base == nil {
		made, err := pl.worktrees.EnsureInitialCommit(ctx, pl.repo, p.Name, p.Description)
		if err != nil {
			return Worktree{}, nil, fmt.Errorf("make initial commit: %w", err)
		}
		if made {
			warnings = []string{"The repository had no commits, so milepost made an initial commit (README.md) to start the worktree from."}
		}
		wt, err := pl.worktrees.Create(ctx, pl.repo, task)
		return wt, warnings, err
	}
	wt, err := pl.worktrees.CreateFrom(ctx, pl.repo, task, base.Base)
	return wt, nil, err
}

// bringUp is what Start and the background start share once the session row
// and its worktree exist: store the copy warnings, start the host and wait for
// claude, and comment on the task. resumed is true when an earlier process of
// the server may have done any of it.
func (m *Manager) bringUp(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, a *model.AgentSession, pl *place, wt Worktree, warnings []string, resumed bool) error {
	bg := context.WithoutCancel(ctx)
	// Stored before the host exists, which is the only time AppendHostEvent is safe.
	if !resumed {
		m.appendWarnings(bg, a.ID, warnings)
	}
	if err := m.launch(ctx, pl, a, wt.Path, &wt); err != nil {
		return err
	}
	if resumed && m.startRecorded(bg, id, a.ID) {
		return nil
	}
	// The tip is unknown yet, so it is recorded at finish. A failure only
	// costs the branch row: the session runs and the owner can add it by hand.
	if _, err := m.st.RecordBranch(bg, actor, id, model.RecordBranchInput{Branch: wt.Branch, AgentID: a.ID}); err != nil {
		slog.Warn("record branch of agent session", "task", display, "session", a.ID, "branch", wt.Branch, "err", err)
	}
	verb := "Started"
	if in.Trigger == model.AgentTriggerSchedule {
		verb = "Auto-started"
	}
	comment := fmt.Sprintf("%s agent session `%s` (%s / %s / %s), worktree `%s`, branch `%s`.",
		verb, a.ID, orDefault(in.Model), orDefault(in.Effort), orDefault(in.PermissionMode), wt.Path, wt.Branch)
	if base != nil {
		comment += fmt.Sprintf(" Branched from `%s` (%s).", base.Branch, base.Task)
	}
	if in.ReleasedBy != "" {
		comment += fmt.Sprintf(" Started outside the auto start hours because its prerequisite %s was closed.", in.ReleasedBy)
	}
	if _, err := m.st.RecordAgentStart(bg, actor, id, comment); err != nil {
		// The session is running; only the bookkeeping failed.
		slog.Error("record agent start", "task", display, "session", a.ID, "err", err)
		return err
	}
	return nil
}

// StartAccepted is what StartAsync answers: the session being brought up and
// the job that tracks it.
type StartAccepted struct {
	Session *model.AgentSession `json:"session"`
	Job     *model.AgentJob     `json:"job"`
}

// StartAsync checks the request like Start, takes the task lock, records the
// session in state starting with no worktree yet and a running start job, and
// brings the session up in a goroutine (the worktree, the host and the wait
// for claude). It returns the session and the job. The errors before the rows
// exist are those of Start except ErrStartFailed. A failure afterwards fails
// the session and the job and is commented on the task.
func (m *Manager) StartAsync(ctx context.Context, actor string, id model.DisplayID, in StartInput) (*StartAccepted, error) {
	d, p, pl, base, unlock, err := m.prepareStart(ctx, id, in)
	if err != nil {
		return nil, err
	}
	return m.startInBackground(ctx, actor, id, d, p, pl, base, unlock, in, nil)
}

// startInBackground is StartAsync after its checks. It releases the task with
// unlock, and calls ended with the outcome when that is not nil.
func (m *Manager) startInBackground(ctx context.Context, actor string, id model.DisplayID, d *model.TaskDetail, p *model.Project, pl *place, base *startBase, unlock func(), in StartInput, w *startWaiter) (*StartAccepted, error) {
	// The request may end any moment after this returns.
	bg := context.WithoutCancel(ctx)
	a, err := m.st.CreateAgentSession(bg, actor, id, model.NewAgentSession{
		Backend: in.Backend, ConversationID: newConversationID(in.Backend),
		Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode, Prompt: in.Prompt,
		PromptImages: uniqueIDs(in.ImageIDs), Trigger: in.Trigger, WaitsForRunner: pl.remote(), ChosenRunnerID: pl.chosen,
		PlannedRunnerID: pl.planned, WithinRunnerLimit: in.WithinRunnerLimit})
	if err != nil {
		unlock()
		return nil, err
	}
	if err := m.adoptPendingImages(p.ID, a.ID, in.ImageIDs); err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		unlock()
		return nil, err
	}
	job, err := m.st.CreateStartJob(bg, actor, id, a.ID)
	if err != nil {
		m.failBeforeWorktree(bg, a.ID, err.Error())
		unlock()
		return nil, err
	}
	if pl.remote() {
		if err := m.st.SaveAgentJobPlan(bg, job.ID, startPlan{Base: base, ReleasedBy: in.ReleasedBy, Runner: pl.q.runner()}); err != nil {
			slog.Error("save start plan", "job", job.ID, "err", err)
		}
	}
	m.setProvisioning(a.ID, pl)
	go func() {
		defer unlock()
		defer m.setProvisioning(a.ID, nil)
		err := m.runStartJob(bg, actor, id, d.DisplayID, in, base, p, pl, a, job, false, w)
		if w != nil {
			w.ended <- err
		}
	}()
	return &StartAccepted{Session: a, Job: job}, nil
}

func (m *Manager) setProvisioning(sessionID string, pl *place) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if pl != nil {
		m.provisioning[sessionID] = pl
	} else {
		delete(m.provisioning, sessionID)
	}
}

func (m *Manager) isProvisioning(sessionID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, ok := m.provisioning[sessionID]
	return ok
}

func (m *Manager) failBeforeWorktree(ctx context.Context, sessionID, reason string) {
	failed := model.AgentFailed
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason}); err != nil {
		slog.Error("mark agent session failed", "session", sessionID, "err", err)
	}
	// An Agent tab opened right after the 202 streams this session.
	m.Notify(sessionID)
}

// runStartJob is the running part of StartAsync. The session fails with the
// reason, the task gets a comment and the job ends, whichever step failed.
func (m *Manager) runStartJob(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, p *model.Project, pl *place, a *model.AgentSession, job *model.AgentJob, resumed bool, w *startWaiter) error {
	if pl.remote() {
		ctx = withWork(ctx, startWork(a.ID))
		defer m.releaseWork(ctx, startWork(a.ID))
	}
	err := m.provisionAndBringUp(ctx, actor, id, display, in, base, p, pl, a, resumed)
	// The jobs of a start are only canceled with it, so this also ends a start
	// that was canceled just before the server stopped.
	if err != nil && pl.remote() && (pl.q.canceled.Load() || errors.Is(err, errWorkCanceled)) {
		m.discardStart(ctx, actor, a.ID, job)
		return ErrStartCanceled
	}
	var reason string
	if err != nil {
		reason = strings.TrimPrefix(err.Error(), ErrStartFailed.Error()+": ")
		if !w.tells() {
			if _, cerr := m.st.AddComment(ctx, actor, id, model.CreateCommentInput{Body: "Start failed: " + reason}); cerr != nil {
				slog.Error("record start failure", "task", display, "err", cerr)
			}
		}
	}
	if _, cerr := m.st.CompleteAgentJob(ctx, job.ID, nil, nil, reason); cerr != nil {
		slog.Error("complete agent job", "job", job.ID, "task", display, "err", cerr)
	}
	return err
}

func (m *Manager) provisionAndBringUp(ctx context.Context, actor string, id model.DisplayID, display string, in StartInput, base *startBase, p *model.Project, pl *place, a *model.AgentSession, resumed bool) error {
	wt, initWarnings, err := m.createWorktree(ctx, pl, display, base, p)
	if err != nil {
		err = fmt.Errorf("create worktree: %w", err)
		m.failBeforeWorktree(ctx, a.ID, err.Error())
		return err
	}
	upd := model.AgentSessionUpdate{WorktreePath: &wt.Path, Branch: &wt.Branch, BaseCommit: &wt.BaseCommit}
	if pl.remote() {
		runnerID := pl.q.runner()
		upd.RunnerID = &runnerID
	}
	if err := m.st.UpdateAgentSession(ctx, a.ID, upd); err != nil {
		m.removeWorktree(ctx, pl, a, wt)
		m.failBeforeWorktree(ctx, a.ID, err.Error())
		return err
	}
	if pl.remote() {
		if a, pl, err = m.takenPlace(ctx, a, pl, wt); err != nil {
			return err
		}
	}
	if resumed && a.HostPID != 0 {
		// The files belong to the agent already.
		return m.bringUp(ctx, actor, id, display, in, base, a, pl, wt, nil, true)
	}
	warnings := append(initWarnings, pl.worktrees.CopyLocalFiles(ctx, pl.repo, wt.Path, p.AgentLocalFiles)...)
	return m.bringUp(ctx, actor, id, display, in, base, a, pl, wt, warnings, resumed)
}

// launch starts the host of a session that was just recorded and waits for
// claude's system/init. A failure goes through failStart, with wt the
// session's worktree or nil for a chat, and is ErrStartFailed. The agent works
// in dir.
func (m *Manager) launch(ctx context.Context, pl *place, a *model.AgentSession, dir string, wt *Worktree) error {
	sessionID := a.ID
	bg := context.WithoutCancel(ctx)
	// Subscribe before the host exists so its first events cannot be missed.
	wake, unsub := m.Subscribe(sessionID)
	defer unsub()
	// A host with a PID was started by the process of the server before this
	// one.
	var proc HostProcess
	if a.HostPID == 0 {
		var err error
		if proc, err = m.launchHost(ctx, pl, a, dir); err != nil {
			if pl.remote() && errors.Is(err, errWorkCanceled) {
				pl.q.cancel()
			}
			return m.failStart(bg, pl, wt, a, proc, fmt.Sprintf("start host: %v", err))
		}
	}
	if proc.PID != 0 {
		if err := m.st.UpdateAgentSession(bg, sessionID, model.AgentSessionUpdate{HostPID: &proc.PID}); err != nil {
			return m.failStart(bg, pl, wt, a, proc, err.Error())
		}
	}
	reason := m.waitForInit(ctx, pl, sessionID, wake)
	if reason == "" && pl.remote() && !pl.q.settle() {
		reason = ErrStartCanceled.Error()
	}
	if reason != "" {
		return m.failStart(bg, pl, wt, a, proc, reason)
	}
	return nil
}

// appendWarnings stores one host/warning event per message. Call it only while
// no host runs for the session. The events are numbered after the spool too,
// see AppendHostEvent.
func (m *Manager) appendWarnings(ctx context.Context, sessionID string, warnings []string) {
	for _, w := range warnings {
		payload, _ := json.Marshal(map[string]string{"message": w})
		if err := m.st.AppendHostEvent(ctx, sessionID, "host/warning", payload, m.spoolMaxSeq(sessionID)); err != nil {
			slog.Error("record local files warning", "session", sessionID, "err", err)
		}
	}
}

// spoolMaxSeq is the largest seq in the session's host spool, or 0 when there
// is no spool or it cannot be read. A previous host may have left events there
// that the server does not have yet, and server-side host events must be
// numbered after them. An unreadable spool only costs that safety, so it is
// logged and the caller numbers after the stored events as before.
func (m *Manager) spoolMaxSeq(sessionID string) int64 {
	if m.cfg.LogDir == "" || sessionID != filepath.Base(sessionID) {
		return 0
	}
	f, err := os.Open(filepath.Join(m.cfg.LogDir, sessionID+".jsonl"))
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			slog.Warn("read host spool", "session", sessionID, "err", err)
		}
		return 0
	}
	defer func() { _ = f.Close() }()
	var max int64
	r := bufio.NewReaderSize(f, 64<<10)
	for {
		line, err := r.ReadBytes('\n')
		// A cut or garbled line is skipped, as the host does.
		var ev struct {
			Seq int64 `json:"seq"`
		}
		if len(line) > 0 && json.Unmarshal(line, &ev) == nil && ev.Seq > max {
			max = ev.Seq
		}
		if err != nil {
			if !errors.Is(err, io.EOF) {
				slog.Warn("read host spool", "session", sessionID, "err", err)
			}
			return max
		}
	}
}

// waitForInit returns "" once claude's system/init event is stored, or the
// reason why it will not come: the host exited, the wait ran out, or ctx ended.
func (m *Manager) waitForInit(ctx context.Context, pl *place, sessionID string, wake <-chan struct{}) string {
	timer := time.NewTimer(m.cfg.StartWait)
	defer timer.Stop()
	var after int64
	for {
		if pl.remote() && pl.q.canceled.Load() {
			return ErrStartCanceled.Error()
		}
		evs, err := m.st.AgentEvents(ctx, sessionID, after, 0)
		if err != nil {
			return err.Error()
		}
		for _, ev := range evs {
			after = ev.Seq
			switch {
			case ev.Source == "claude" && ev.Type == "system/init":
				return ""
			case ev.Source == "host" && ev.Type == "host/exit":
				var x struct {
					Message string   `json:"message"`
					Stderr  []string `json:"stderr"`
				}
				_ = json.Unmarshal(ev.Payload, &x)
				if x.Message == "" {
					x.Message = "the host exited before claude started"
				}
				// The message has only the last line. failStart adds the host log
				// of a local session, but a remote one's log is on its runner.
				if pl.remote() && len(x.Stderr) > 1 {
					out := strings.Join(x.Stderr, "\n")
					x.Message += "\n" + strings.ToValidUTF8(out[max(len(out)-logTailBytes, 0):], "")
				}
				return x.Message
			}
		}
		select {
		case <-wake:
		case <-timer.C:
			// A machine that went to sleep goes on when it wakes up.
			if pl.remote() && m.runnerAway(ctx, pl) {
				timer.Reset(m.cfg.StartWait)
				continue
			}
			return fmt.Sprintf("claude did not start within %s", m.cfg.StartWait)
		case <-ctx.Done():
			return "start was canceled"
		}
	}
}

// failStart marks the session failed with the reason (the host log's tail
// when there is one), stops the host and removes the worktree. A chat has no
// worktree (wt nil): its host is only stopped.
func (m *Manager) failStart(ctx context.Context, pl *place, wt *Worktree, a *model.AgentSession, proc HostProcess, reason string) error {
	ctx = withoutWork(ctx)
	sessionID := a.ID
	if tail := m.logTail(sessionID); tail != "" {
		reason = reason + "\n" + tail
	}
	failed := model.AgentFailed
	// A start that failed on the sign-in has no conversation to resume, so the
	// resumer starts a new session once the retry time has come. A chat (wt
	// nil) has no auto resume; the store checks the task and the setting too.
	signedOut := wt != nil && signin.Failure(reason)
	if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{State: &failed, StateDetail: &reason, RetrySignIn: signedOut}); err != nil {
		slog.Error("mark agent session failed", "session", sessionID, "err", err)
	}
	m.Notify(sessionID)
	// The host (and a claude it has not yet stopped) may still write into the
	// tree, so it has to be gone before the tree is removed.
	stopped := m.stopHost(proc)
	if wt != nil && pl.remote() {
		// This waits for the host to be gone, see cleanRunner.
		m.removeWorktree(ctx, pl, a, *wt)
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	if wt == nil {
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	if !stopped {
		// A live writer may still be in the tree: keep it for the owner.
		reason += "\nThe host did not exit, so the worktree was kept: " + wt.Path
		if err := m.st.UpdateAgentSession(ctx, sessionID, model.AgentSessionUpdate{StateDetail: &reason}); err != nil {
			slog.Error("update agent session detail", "session", sessionID, "err", err)
		}
		return fmt.Errorf("%w: %s", ErrStartFailed, reason)
	}
	m.removeWorktree(ctx, pl, a, *wt)
	return fmt.Errorf("%w: %s", ErrStartFailed, reason)
}

// removeWorktree forces the removal: a session that never started holds no
// owner work, and a claude that is still dying may have left files behind.
func (m *Manager) removeWorktree(ctx context.Context, pl *place, a *model.AgentSession, wt Worktree) {
	if pl.remote() {
		m.removeRemote(ctx, model.RunnerCleanup{RunnerID: pl.q.runner(), ProjectID: a.ProjectID, SessionID: a.ID, RepoPath: pl.repo,
			WorktreePath: wt.Path, Branch: wt.Branch, Step: model.CleanupForce, Reason: "The session did not start"})
		return
	}
	if err := m.checkPlace(pl); err != nil {
		slog.Warn("refuse worktree removal", "path", wt.Path, "err", err)
		return
	}
	if err := pl.worktrees.RemoveForce(ctx, pl.repo, wt.Path, wt.Branch); err != nil {
		slog.Warn("remove worktree of a failed start", "path", wt.Path, "err", err)
	}
}

// logTail returns the end of the session's host log, or "".
func (m *Manager) logTail(sessionID string) string {
	if m.cfg.LogDir == "" {
		return ""
	}
	f, err := os.Open(filepath.Join(m.cfg.LogDir, sessionID+".log"))
	if err != nil {
		return ""
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return ""
	}
	off := max(fi.Size()-logTailBytes, 0)
	buf := make([]byte, fi.Size()-off)
	if _, err := f.ReadAt(buf, off); err != nil {
		return ""
	}
	return strings.TrimSpace(string(buf))
}
