package autostart

import (
	"context"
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
// a failed start (design 3.6).
const maxFailures = 3

const (
	reasonUsageLimit = "usage limit reached"
	reasonFailures   = "3 auto starts failed in a row"
)

// Store is what the scheduler reads and writes.
type Store interface {
	AutoStartSettings(ctx context.Context) (model.AutoStartSettings, error)
	WorkingAgentSessions(ctx context.Context) (int, error)
	AutoStartCandidates(ctx context.Context, projectIDs []string, triedSince time.Time) ([]model.AutoStartCandidate, error)
	AgentRateLimitRejectedSince(ctx context.Context, since time.Time) (bool, error)
	AddComment(ctx context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error)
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

// Run ticks every interval and on Wake until ctx ends.
func (s *Scheduler) Run(ctx context.Context, every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-s.wake:
		}
		s.Tick(ctx)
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
	}
	return s.stopped
}

func (s *Scheduler) stop(reason string) {
	s.mu.Lock()
	s.stopped = reason
	s.mu.Unlock()
	slog.Info("auto start stopped until the window ends", "reason", reason)
}

// Tick starts sessions on the next candidates, one at a time, while a period
// is active and fewer than MaxWorking sessions are working.
func (s *Scheduler) Tick(ctx context.Context) {
	s.tick.Lock()
	defer s.tick.Unlock()
	cfg, err := s.st.AutoStartSettings(ctx)
	if err != nil {
		slog.Error("auto start: read settings", "err", err)
		return
	}
	if !cfg.Enabled || s.unavailable() != "" {
		return
	}
	for ctx.Err() == nil {
		// Checked on every round because a start may take half a minute and
		// the window may end meanwhile.
		start, _, ok := ActivePeriod(cfg.Windows, s.now())
		if !ok || s.enter(start) != "" {
			return
		}
		rejected, err := s.st.AgentRateLimitRejectedSince(ctx, start)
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
		c, ok := s.next(ctx, cfg, start)
		if !ok {
			return
		}
		s.startOne(ctx, cfg, c)
	}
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

func (s *Scheduler) startOne(ctx context.Context, cfg model.AutoStartSettings, c model.AutoStartCandidate) {
	in := agent.StartInput{
		Prompt:         renderPrompt(cfg.Prompt, c, cfg.AppURL),
		Model:          cfg.Model,
		Effort:         cfg.Effort,
		PermissionMode: cfg.PermissionMode,
		Trigger:        model.AgentTriggerSchedule,
	}
	sess, err := s.starter.Start(ctx, Actor, c.DisplayID, in)
	if err == nil {
		s.mu.Lock()
		s.failures = 0
		s.mu.Unlock()
		slog.Info("auto start: started agent session", "task", c.DisplayID.String(), "session", sess.ID)
		return
	}
	slog.Info("auto start: start failed", "task", c.DisplayID.String(), "err", err)
	if _, cerr := s.st.AddComment(ctx, Actor, c.DisplayID, model.CreateCommentInput{
		Body: "Auto start failed: " + err.Error()}); cerr != nil {
		slog.Error("auto start: add failure comment", "task", c.DisplayID.String(), "err", cerr)
	}
	s.mu.Lock()
	s.failures++
	n := s.failures
	s.mu.Unlock()
	if n >= maxFailures {
		s.stop(reasonFailures)
	}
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
	if !cfg.Enabled {
		return out, nil
	}
	if reason := s.unavailable(); reason != "" {
		out.State, out.Reason = model.AutoStartUnavailable, reason
		return out, nil
	}
	now := s.now()
	start, end, ok := ActivePeriod(cfg.Windows, now)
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
		rejected, err := s.st.AgentRateLimitRejectedSince(ctx, start)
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
