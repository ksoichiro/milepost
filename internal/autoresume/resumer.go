// Package autoresume resumes agent sessions that stopped on the Claude or Codex
// usage limit once the limit has reset (design 4.3).
package autoresume

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/signin"
	"github.com/ksoichiro/milepost/internal/store"
)

// Actor is the actor of everything the resumer writes.
const Actor = "milepost-auto-resume"

// Message is sent to a session whose usage limit has reset. It is English on
// purpose: Claude goes on in the conversation's language anyway.
const Message = "The usage limit has reset. Continue where you left off."

// SignInMessage is sent to a session that stopped on a failed sign-in, once the
// retry time has come. If the sign-in is still missing the turn ends at once
// with the same error and the store schedules the next retry.
const SignInMessage = "Sign-in was restored. Continue where you left off."

// MaxInARow is how many resumes in a row may end in the usage limit again
// before the resumer gives up on the session. Sign-in retries are bounded by
// store.SignInGiveUp instead.
const MaxInARow = 3

// Store is what the resumer reads and writes.
type Store interface {
	AutoStartSettings(ctx context.Context) (model.AutoStartSettings, error)
	WorkingAgentSessions(ctx context.Context) (int, error)
	RunnerSlots(ctx context.Context) (map[string]model.RunnerSlots, error)
	DueAgentResumes(ctx context.Context, now time.Time) ([]model.AgentResumeCandidate, error)
	TakeAgentResume(ctx context.Context, sessionID string, now time.Time, maxCount int) (store.ResumeOutcome, error)
	RestoreAgentResume(ctx context.Context, sessionID string, at time.Time, kind string) error
	AnnounceAgentResumed(ctx context.Context, sessionID string) error
	AgentRestartInput(ctx context.Context, sessionID string) (model.AgentRestartInput, error)
	AddComment(ctx context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error)
}

// Sender sends the resume message to a session, as agent.Manager does. It
// refuses a finished session with agent.ErrFinishedNotResumed.
type Sender interface {
	SendAutoResume(ctx context.Context, sessionID, text string, imageIDs []string) error
}

// Starter starts a new session for a task, as agent.Manager does.
type Starter interface {
	Start(ctx context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error)
}

var (
	_ Store   = (*store.Store)(nil)
	_ Sender  = (*agent.Manager)(nil)
	_ Starter = (*agent.Manager)(nil)
)

// Resumer sends Message to the sessions whose resume time has come, keeping
// at most MaxWorking sessions working.
type Resumer struct {
	st          Store
	sender      Sender
	starter     Starter
	unavailable func() string
	now         func() time.Time
	// place is nil when everything is on the server's machine.
	place func(ctx context.Context, c model.AgentResumeCandidate) agent.StartPlace

	// tick serializes Tick; mu guards waiting.
	tick  sync.Mutex
	slots *sync.Mutex
	mu    sync.Mutex
	// waiting remembers the sessions already logged as waiting for a slot, per
	// resume time, so the log is not repeated every minute.
	waiting map[string]time.Time
}

// New returns a resumer. unavailable returns "" when agent sessions can be
// used and the reason otherwise.
func New(st Store, sender Sender, unavailable func() string, now func() time.Time) *Resumer {
	return &Resumer{st: st, sender: sender, unavailable: unavailable, now: now,
		waiting: map[string]time.Time{}}
}

// SetStarter sets what restarts a session that failed to start on the sign-in.
// Without one such a session is left alone.
func (r *Resumer) SetStarter(s Starter) { r.starter = s }

// SetPlace sets what tells on which machine a session goes on. Its resume waits
// while that one cannot be reached or has no free slot.
func (r *Resumer) SetPlace(f func(ctx context.Context, c model.AgentResumeCandidate) agent.StartPlace) {
	r.place = f
}

// SetSlotMutex coordinates slot allocation with auto start.
func (r *Resumer) SetSlotMutex(mu *sync.Mutex) { r.slots = mu }

// Run waits for delay, ticks, then ticks every interval until ctx ends. The
// delay lets the manager's sweep find out which hosts survived a restart:
// until then it treats every session as having a live host, and a message to a
// dead one would be lost.
func (r *Resumer) Run(ctx context.Context, delay, every time.Duration) {
	if delay > 0 {
		select {
		case <-ctx.Done():
			return
		case <-time.After(delay):
		}
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		r.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Tick resumes the due sessions in order while fewer than MaxWorking are
// working and their runner has a free slot. Auto start being off or outside its
// windows does not matter (design 4.3). Sessions that do not fit keep their
// resume time and do not hold up those on other runners.
func (r *Resumer) Tick(ctx context.Context) {
	r.tick.Lock()
	defer r.tick.Unlock()
	if r.slots != nil {
		r.slots.Lock()
		defer r.slots.Unlock()
	}
	if r.sender == nil || r.unavailable() != "" {
		return
	}
	now := r.now()
	due, err := r.st.DueAgentResumes(ctx, now)
	if err != nil {
		slog.Error("auto resume: list due resumes", "err", err)
		return
	}
	r.forget(due)
	if len(due) == 0 {
		return
	}
	cfg, err := r.st.AutoStartSettings(ctx)
	if err != nil {
		slog.Error("auto resume: read settings", "err", err)
		return
	}
	working, err := r.st.WorkingAgentSessions(ctx)
	if err != nil {
		slog.Error("auto resume: count working sessions", "err", err)
		return
	}
	slots, err := r.st.RunnerSlots(ctx)
	if err != nil {
		slog.Error("auto resume: read runner limits", "err", err)
		return
	}
	for _, c := range due {
		if ctx.Err() != nil {
			return
		}
		at := agent.StartPlace{RunnerID: model.LocalRunnerID}
		if r.place != nil {
			at = r.place(ctx, c)
		}
		on, known := slots[at.RunnerID]
		if at.Away != "" {
			continue
		}
		if working >= cfg.MaxWorking {
			r.logWaiting(c, "", working, cfg.MaxWorking)
			continue
		}
		if on.Full() {
			r.logWaiting(c, on.Name, on.Working, on.Max)
			continue
		}
		if r.resume(ctx, c, now) {
			working++
			if known {
				on.Working++
				slots[at.RunnerID] = on
			}
		}
	}
}

// resume claims and sends one resume and reports whether a message went out.
func (r *Resumer) resume(ctx context.Context, c model.AgentResumeCandidate, now time.Time) bool {
	out, err := r.st.TakeAgentResume(ctx, c.SessionID, now, MaxInARow)
	if err != nil {
		slog.Error("auto resume: take resume", "session", c.SessionID, "err", err)
		return false
	}
	switch out {
	case store.ResumeExhausted:
		slog.Info("auto resume: stopped, the usage limit was hit again and again",
			"task", c.Task.String(), "session", c.SessionID)
		r.comment(ctx, c.Task, "Auto resume stopped: the usage limit was hit 3 times in a row.")
		return false
	case store.ResumeExpired:
		slog.Info("auto resume: stopped, the sign-in was not restored in time",
			"task", c.Task.String(), "session", c.SessionID)
		r.comment(ctx, c.Task, "Auto resume stopped: the sign-in was not restored within 24 hours.")
		return false
	case store.ResumeFull:
		// The owner took the slot after it was looked at.
		slog.Info("auto resume: wait for a slot on the runner", "task", c.Task.String(), "session", c.SessionID)
		return false
	case store.ResumeSend:
	default:
		// The session is working again or done; its resume time is cleared.
		return false
	}
	if c.Restart {
		return r.restart(ctx, c)
	}
	msg := Message
	if c.Kind == model.ResumeKindSignIn {
		msg = SignInMessage
	}
	if err := r.sender.SendAutoResume(ctx, c.SessionID, msg, nil); err != nil {
		if errors.Is(err, agent.ErrFinishedNotResumed) {
			// The owner finished the session after the claim. Nothing to resume
			// and nothing to tell the owner, as for ResumeGone.
			slog.Info("auto resume: skipped, the session was finished", "task", c.Task.String(), "session", c.SessionID)
			return false
		}
		if ctx.Err() != nil && errors.Is(err, context.Canceled) {
			// The server is shutting down, so the message did not fail on its
			// own account. Keep the resume for the next start. Any other error
			// is the message's own failure, even if the shutdown began at the
			// same time, and the owner must hear of it.
			if rerr := r.st.RestoreAgentResume(context.WithoutCancel(ctx), c.SessionID, c.ResumeAt, c.Kind); rerr != nil {
				slog.Error("auto resume: restore resume", "session", c.SessionID, "err", rerr)
			}
			return false
		}
		slog.Info("auto resume: send failed", "task", c.Task.String(), "session", c.SessionID, "err", err)
		r.comment(ctx, c.Task, "Auto resume failed: "+err.Error())
		return false
	}
	if err := r.st.AnnounceAgentResumed(ctx, c.SessionID); err != nil {
		slog.Error("auto resume: announce", "session", c.SessionID, "err", err)
	}
	slog.Info("auto resume: resumed session", "task", c.Task.String(), "session", c.SessionID)
	return true
}

// restart starts a new session in place of one that failed before claude
// started, from the same inputs, and reports whether it did. A start that fails
// on the sign-in again has scheduled its own next retry (the manager does), so
// that is only logged: a comment every 15 minutes for a day would bury the task.
func (r *Resumer) restart(ctx context.Context, c model.AgentResumeCandidate) bool {
	if r.starter == nil {
		return false
	}
	in, err := r.st.AgentRestartInput(ctx, c.SessionID)
	if err != nil {
		slog.Error("auto resume: read restart input", "session", c.SessionID, "err", err)
		return false
	}
	a, err := r.starter.Start(ctx, in.Actor, c.Task, agent.StartInput{
		Prompt: in.Prompt, Model: in.Model, Effort: in.Effort, PermissionMode: in.PermissionMode,
		Backend: in.Backend, Trigger: in.Trigger, Runner: in.Runner, WithinRunnerLimit: true})
	switch {
	case err == nil:
	case ctx.Err() != nil:
		// The server is shutting down. Start wraps the cancel in ErrStartFailed
		// text, so errors.Is would not see it. Put the retry back when no new
		// session exists yet, and do not tell the owner about a shutdown.
		if rerr := r.st.RestoreAgentResume(context.WithoutCancel(ctx), c.SessionID, c.ResumeAt, c.Kind); rerr != nil {
			slog.Error("auto resume: restore resume", "session", c.SessionID, "err", rerr)
		}
		return false
	case errors.Is(err, store.ErrRunnerFull):
		slog.Info("auto resume: wait for a slot on the runner", "task", c.Task.String(), "session", c.SessionID, "reason", err)
		if rerr := r.st.RestoreAgentResume(context.WithoutCancel(ctx), c.SessionID, c.ResumeAt, c.Kind); rerr != nil {
			slog.Error("auto resume: restore resume", "session", c.SessionID, "err", rerr)
		}
		return false
	case errors.Is(err, agent.ErrStartCanceled):
		slog.Info("auto resume: the restart was canceled", "task", c.Task.String(), "session", c.SessionID)
		return false
	case errors.Is(err, store.ErrConflict):
		// The owner (or auto start) took the task over; nothing to restart.
		slog.Info("auto resume: restart skipped, the task is busy", "task", c.Task.String(), "session", c.SessionID)
		return false
	case errors.Is(err, agent.ErrStartFailed) && signin.Failure(err.Error()):
		slog.Info("auto resume: restart failed, still not signed in", "task", c.Task.String(), "session", c.SessionID)
		return false
	default:
		slog.Info("auto resume: restart failed", "task", c.Task.String(), "session", c.SessionID, "err", err)
		r.comment(ctx, c.Task, "Auto resume failed: "+err.Error())
		return false
	}
	slog.Info("auto resume: restarted session", "task", c.Task.String(), "session", c.SessionID, "new", a.ID)
	r.comment(ctx, c.Task, fmt.Sprintf("Auto resume started agent session `%s` again after the sign-in failure.", a.ID))
	return true
}

func (r *Resumer) comment(ctx context.Context, id model.DisplayID, body string) {
	// The comment is the owner's only trace, so a shutdown right after the
	// failure must not drop it.
	if _, err := r.st.AddComment(context.WithoutCancel(ctx), Actor, id, model.CreateCommentInput{Body: body}); err != nil {
		slog.Error("auto resume: add comment", "task", id.String(), "err", err)
	}
}

// logWaiting names the runner that has no slot, or none when max_working is
// reached.
func (r *Resumer) logWaiting(c model.AgentResumeCandidate, runner string, working, max int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if at, ok := r.waiting[c.SessionID]; ok && at.Equal(c.ResumeAt) {
		return
	}
	r.waiting[c.SessionID] = c.ResumeAt
	slog.Info("auto resume: waiting for a slot", "task", c.Task.String(), "session", c.SessionID,
		"runner", runner, "working", working, "max", max)
}

// forget drops the sessions that are no longer due, so the map stays small
// and a later resume time is logged again.
func (r *Resumer) forget(due []model.AgentResumeCandidate) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.waiting) == 0 {
		return
	}
	still := make(map[string]bool, len(due))
	for _, c := range due {
		still[c.SessionID] = true
	}
	for id := range r.waiting {
		if !still[id] {
			delete(r.waiting, id)
		}
	}
}
