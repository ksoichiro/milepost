package autostart

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
)

// Actor is the actor of everything the scheduler writes.
const Actor = "fuda-auto-start"

// maxFailures is the backstop for a usage limit that claude reports only as
// a failed start or a first turn ending in an error (design 3.6).
const maxFailures = 3

const (
	reasonUsageLimit = "usage limit reached"
	reasonFailures   = "3 auto starts failed in a row"
)

// Store is what the scheduler reads and writes.
type Store interface {
	AutoStartSettings(ctx context.Context) (model.AutoStartSettings, error)
	AutoStartOverride(ctx context.Context) (*model.AutoStartOverride, error)
	ExpireAutoStartOverride(ctx context.Context, until time.Time) error
	WorkingAgentSessions(ctx context.Context) (int, error)
	AutoStartCandidates(ctx context.Context, projectIDs []string, triedSince time.Time) ([]model.AutoStartCandidate, error)
	AgentRateLimitRejectedSince(ctx context.Context, since time.Time, backend string) (bool, error)
	AddComment(ctx context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error)
	AgentFirstResult(ctx context.Context, sessionID string) (found, isError bool, detail string, err error)
	GetAgentSession(ctx context.Context, sessionID string) (*model.AgentSession, error)
}

// Starter starts an agent session, as agent.Manager does.
type Starter interface {
	Start(ctx context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error)
}

var (
	_ Store   = (*store.Store)(nil)
	_ Starter = (*agent.Manager)(nil)
)

// Scheduler starts agent sessions on todo tasks inside the auto start
// periods, keeping at most MaxWorking sessions working.
type Scheduler struct {
	st          Store
	starter     Starter
	unavailable func() string
	now         func() time.Time
	wake        chan struct{}

	// tick serializes Tick, which may wait for a start for half a minute;
	// mu guards the period state below so Status does not wait for it.
	tick sync.Mutex
	mu   sync.Mutex
	// The state belongs to the period that started at period. It is in
	// memory only: after a restart, scheduled session rows stand in for
	// tried (design 3.5).
	period   time.Time
	tried    map[model.DisplayID]bool
	missing  map[model.DisplayID]bool
	failures int
	stopped  string
	// last is the session started most recently in the period, whose first
	// turn is checked on the next tick before it counts as a success.
	last *started
}

type started struct {
	sessionID string
	task      model.DisplayID
}

// New returns a scheduler. unavailable returns "" when agent sessions can be
// started and the reason otherwise.
func New(st Store, starter Starter, unavailable func() string, now func() time.Time) *Scheduler {
	return &Scheduler{
		st: st, starter: starter, unavailable: unavailable, now: now,
		wake: make(chan struct{}, 1),
	}
}

// Wake asks Run for a tick now, for example after the settings changed. It
// never blocks: a wake already pending covers this one.
func (s *Scheduler) Wake() {
	select {
	case s.wake <- struct{}{}:
	default:
	}
}

// Run ticks once now, then every interval and on Wake until ctx ends.
func (s *Scheduler) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		s.Tick(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
	}
}

// enter switches the state to the period starting at start, resetting it
// when that is a new period, and returns the stop reason of the period.
func (s *Scheduler) enter(start time.Time) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.period.Equal(start) || s.tried == nil {
		s.period = start
		s.tried = map[model.DisplayID]bool{}
		s.missing = map[model.DisplayID]bool{}
		s.failures = 0
		s.stopped = ""
		s.last = nil
	}
	return s.stopped
}

func (s *Scheduler) stop(reason string) {
	s.mu.Lock()
	s.stopped = reason
	s.mu.Unlock()
	slog.Info("auto start stopped until the window ends", "reason", reason)
}

// governing returns the period that governs now and whether the scheduler is
// active in it. A manual override wins over `enabled` and the windows: "on"
// is one period from its start to its end, "off" is no period. An override
// that has ended counts as none; clear also deletes it (Tick does, Status does
// not write).
func (s *Scheduler) governing(ctx context.Context, cfg model.AutoStartSettings, now time.Time, clear bool) (start, end time.Time, ok bool, over *model.AutoStartOverride, err error) {
	over, err = s.st.AutoStartOverride(ctx)
	if err != nil {
		return start, end, false, nil, err
	}
	if over != nil && !now.Before(over.Until) {
		if clear {
			if err := s.st.ExpireAutoStartOverride(ctx, over.Until); err != nil {
				return start, end, false, nil, err
			}
			slog.Info("auto start: manual override ended", "mode", over.Mode)
		}
		over = nil
	}
	switch {
	case over != nil && over.Mode == model.AutoStartOverrideOn:
		return over.Since, over.Until, true, over, nil
	case over != nil:
		return start, end, false, over, nil
	case !cfg.Enabled:
		return start, end, false, nil, nil
	}
	start, end, ok = ActivePeriod(cfg.Windows, now)
	return start, end, ok, nil, nil
}

// Tick starts a session on the next candidate while a period is active and
// fewer than MaxWorking sessions are working. It starts at most one: a first
// turn that ends at once (a usage limit reported as a failed turn) frees its
// slot right away, and starting on in the same tick would drain the Todo
// list before that failure is seen. Failed starts do not end the tick.
func (s *Scheduler) Tick(ctx context.Context) {
	s.tick.Lock()
	defer s.tick.Unlock()
	for ctx.Err() == nil {
		// Read on every round: a failed start may take half a minute, and the
		// owner may turn auto start off or the window may end meanwhile.
		cfg, err := s.st.AutoStartSettings(ctx)
		if err != nil {
			slog.Error("auto start: read settings", "err", err)
			return
		}
		start, _, ok, _, err := s.governing(ctx, cfg, s.now(), true)
		if err != nil {
			slog.Error("auto start: read override", "err", err)
			return
		}
		if !ok || s.unavailable() != "" || s.enter(start) != "" {
			return
		}
		rejected, err := s.st.AgentRateLimitRejectedSince(ctx, start, cfg.Backend)
		if err != nil {
			slog.Error("auto start: read rate limit", "err", err)
			return
		}
		if rejected {
			s.stop(reasonUsageLimit)
			return
		}
		working, err := s.st.WorkingAgentSessions(ctx)
		if err != nil {
			slog.Error("auto start: count working sessions", "err", err)
			return
		}
		if working >= cfg.MaxWorking {
			return
		}
		if !s.checkLast(ctx) {
			return
		}
		c, ok := s.next(ctx, cfg, start)
		if !ok {
			return
		}
		if s.startOne(ctx, cfg, c) {
			return
		}
	}
}

// checkLast settles the session started last: a first turn that ended in an
// error, or a session that became failed without any result (it died after
// system/init), counts as a failed start. One that succeeded or is still
// going resets the count. It returns false when the tick should end (a store error, or
// the failure stopped the period).
func (s *Scheduler) checkLast(ctx context.Context) bool {
	s.mu.Lock()
	last := s.last
	s.mu.Unlock()
	if last == nil {
		return true
	}
	found, isError, detail, err := s.st.AgentFirstResult(ctx, last.sessionID)
	if err != nil {
		slog.Error("auto start: read first result", "session", last.sessionID, "err", err)
		return false
	}
	if !found {
		sess, err := s.st.GetAgentSession(ctx, last.sessionID)
		switch {
		case errors.Is(err, store.ErrNotFound):
			// The owner deleted it: nothing to judge.
		case err != nil:
			slog.Error("auto start: read session", "session", last.sessionID, "err", err)
			return false
		case sess.State == model.AgentFailed:
			isError, detail = true, "the session failed before its first turn ended"
		}
	}
	s.mu.Lock()
	s.last = nil
	s.mu.Unlock()
	if isError {
		slog.Info("auto start: first turn failed", "task", last.task.String(), "session", last.sessionID, "detail", detail)
		return !s.fail(ctx, last.task, detail)
	}
	s.mu.Lock()
	s.failures = 0
	s.mu.Unlock()
	return true
}

// fail records a failed auto start on the task and counts it. It reports
// whether the backstop stopped the period.
func (s *Scheduler) fail(ctx context.Context, id model.DisplayID, reason string) bool {
	// The comment is the owner's only trace of a failure without a session,
	// so a shutdown beginning right after the failure must not drop it.
	if _, err := s.st.AddComment(context.WithoutCancel(ctx), Actor, id, model.CreateCommentInput{
		Body: "Auto start failed: " + reason}); err != nil {
		slog.Error("auto start: add failure comment", "task", id.String(), "err", err)
	}
	s.mu.Lock()
	s.failures++
	n := s.failures
	s.mu.Unlock()
	if n >= maxFailures {
		s.stop(reasonFailures)
		return true
	}
	return false
}

// next returns the first candidate not tried in this period whose
// repository exists.
func (s *Scheduler) next(ctx context.Context, cfg model.AutoStartSettings, start time.Time) (model.AutoStartCandidate, bool) {
	cands, err := s.st.AutoStartCandidates(ctx, cfg.ProjectIDs, start)
	if err != nil {
		slog.Error("auto start: list candidates", "err", err)
		return model.AutoStartCandidate{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range cands {
		if s.tried[c.DisplayID] {
			continue
		}
		// Not marked tried: the directory may come back within the period.
		if fi, err := os.Stat(c.RepoPath); err != nil || !fi.IsDir() {
			if !s.missing[c.DisplayID] {
				// Logged once per period, not on every tick.
				s.missing[c.DisplayID] = true
				slog.Info("auto start: skip task, repository is not a directory",
					"task", c.DisplayID.String(), "repo_path", c.RepoPath)
			}
			continue
		}
		s.tried[c.DisplayID] = true
		return c, true
	}
	return model.AutoStartCandidate{}, false
}

// startOne starts the candidate and reports whether a session was started.
func (s *Scheduler) startOne(ctx context.Context, cfg model.AutoStartSettings, c model.AutoStartCandidate) bool {
	in := agent.StartInput{
		Prompt:         renderPrompt(cfg.Prompt, c, cfg.AppURL),
		Backend:        cfg.Backend,
		Model:          cfg.Model,
		Effort:         cfg.Effort,
		PermissionMode: cfg.PermissionMode,
		Trigger:        model.AgentTriggerSchedule,
	}
	sess, err := s.starter.Start(ctx, Actor, c.DisplayID, in)
	switch {
	case err == nil:
		s.mu.Lock()
		s.last = &started{sessionID: sess.ID, task: c.DisplayID}
		s.mu.Unlock()
		slog.Info("auto start: started agent session", "task", c.DisplayID.String(), "session", sess.ID)
		return true
	case ctx.Err() != nil:
		// The server is shutting down; the task did nothing wrong.
		slog.Info("auto start: start cut short by shutdown", "task", c.DisplayID.String(), "err", err)
	case errors.Is(err, store.ErrConflict):
		// The owner started it by hand meanwhile; it stays marked tried.
		slog.Info("auto start: skip task, a session is already being started", "task", c.DisplayID.String(), "err", err)
	default:
		slog.Info("auto start: start failed", "task", c.DisplayID.String(), "err", err)
		s.fail(ctx, c.DisplayID, err.Error())
	}
	return false
}

var placeholder = regexp.MustCompile(`\{(id|title|url)\}`)

// renderPrompt fills the template as the web launch template does: in one
// pass, so a title that contains "{id}" is kept as written.
func renderPrompt(template string, c model.AutoStartCandidate, appURL string) string {
	id := c.DisplayID.String()
	values := map[string]string{
		"id":    id,
		"title": c.Title,
		"url":   strings.TrimSuffix(appURL, "/") + "/p/" + c.Prefix + "/tasks/" + id,
	}
	return placeholder.ReplaceAllStringFunc(template, func(m string) string {
		return values[m[1:len(m)-1]]
	})
}

// Status reports the scheduler's state for the status line.
func (s *Scheduler) Status(ctx context.Context) (model.AutoStartStatus, error) {
	cfg, err := s.st.AutoStartSettings(ctx)
	if err != nil {
		return model.AutoStartStatus{}, err
	}
	working, err := s.st.WorkingAgentSessions(ctx)
	if err != nil {
		return model.AutoStartStatus{}, err
	}
	out := model.AutoStartStatus{State: model.AutoStartOff, Working: working, MaxWorking: cfg.MaxWorking}
	out.TimeZone, out.UTCOffsetMinutes = model.ZoneOf(s.now())
	now := s.now()
	start, end, ok, over, err := s.governing(ctx, cfg, now, false)
	if err != nil {
		return model.AutoStartStatus{}, err
	}
	out.Override = over
	if over != nil && over.Mode == model.AutoStartOverrideOff {
		out.Until = &over.Until
		return out, nil
	}
	if over == nil && !cfg.Enabled {
		return out, nil
	}
	if reason := s.unavailable(); reason != "" {
		out.State, out.Reason = model.AutoStartUnavailable, reason
		return out, nil
	}
	if !ok {
		out.State = model.AutoStartWaiting
		if next, ok := NextStart(cfg.Windows, now); ok {
			out.Next = &next
		}
		return out, nil
	}
	out.Until = &end
	s.mu.Lock()
	stopped := ""
	if s.period.Equal(start) {
		stopped = s.stopped
	}
	s.mu.Unlock()
	if stopped == "" {
		// A rejection since the last tick shows before the next one runs.
		rejected, err := s.st.AgentRateLimitRejectedSince(ctx, start, cfg.Backend)
		if err != nil {
			return model.AutoStartStatus{}, err
		}
		if rejected {
			stopped = reasonUsageLimit
		}
	}
	out.State = model.AutoStartActive
	if stopped != "" {
		out.State, out.Reason = model.AutoStartStopped, stopped
	}
	return out, nil
}
