package autostart

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/runner"
	"github.com/ksoichiro/milepost/internal/signin"
	"github.com/ksoichiro/milepost/internal/store"
)

// Actor is the actor of everything the scheduler writes.
const Actor = "milepost-auto-start"

// maxFailures is the backstop for a usage limit that claude reports only as
// a failed start or a first turn ending in an error (design 3.6).
const maxFailures = 3

const (
	reasonUsageLimit = "usage limit reached"
	reasonSignedOut  = "not signed in"
	reasonFailures   = "3 auto starts failed in a row"
)

// Store is what the scheduler reads and writes.
type Store interface {
	AutoStartSettings(ctx context.Context) (model.AutoStartSettings, error)
	LaunchTemplate(ctx context.Context) (string, error)
	AutoStartOverride(ctx context.Context) (*model.AutoStartOverride, error)
	ExpireAutoStartOverride(ctx context.Context, until time.Time) error
	WorkingAgentSessions(ctx context.Context) (int, error)
	RunnerSlots(ctx context.Context) (map[string]model.RunnerSlots, error)
	DueAgentResumes(ctx context.Context, now time.Time) ([]model.AgentResumeCandidate, error)
	AutoStartCandidates(ctx context.Context, triedSince time.Time) ([]model.AutoStartCandidate, error)
	ReleasedAutoStartCandidates(ctx context.Context) ([]model.AutoStartCandidate, error)
	DropAutoStartRelease(ctx context.Context, id model.DisplayID) error
	AgentRateLimitRejectedUntil(ctx context.Context, since time.Time, runnerID, backend string) (bool, time.Time, error)
	UsageRunner(ctx context.Context) (string, error)
	LatestAgentRateLimit(ctx context.Context, runnerID, backend string) (model.AgentRateLimit, error)
	AddComment(ctx context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error)
	AgentFirstResult(ctx context.Context, sessionID string) (found, isError bool, detail string, err error)
	GetAgentSession(ctx context.Context, sessionID string) (*model.AgentSession, error)
}

// Starter starts an agent session, as agent.Manager does.
type Starter interface {
	Start(ctx context.Context, actor string, id model.DisplayID, in agent.StartInput) (*model.AgentSession, error)
	// AbandonStart removes a session that hit the usage limit on its first
	// turn, with its worktree, so the task can start on another backend.
	AbandonStart(ctx context.Context, actor, sessionID string) error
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
	repos       runner.RepoReader
	// place and resumePlace are nil when everything is on the server's machine.
	place       func(ctx context.Context, id model.DisplayID, backend string) (agent.StartPlace, error)
	resumePlace func(ctx context.Context, c model.AgentResumeCandidate) agent.StartPlace
	wake        chan struct{}
	// onSwitch is told about each start on a backend other than the first.
	onSwitch func(model.AutoStartSwitch)
	// defaultLanguage fills {language} for a project without a refine language.
	defaultLanguage string

	// tick serializes Tick, which may wait for a start for half a minute;
	// mu guards the period state below so Status does not wait for it.
	tick  sync.Mutex
	slots *sync.Mutex
	mu    sync.Mutex
	// The state belongs to the period that started at period. It is in
	// memory only: after a restart, scheduled session rows stand in for
	// tried (design 3.5).
	period   time.Time
	tried    map[model.DisplayID]bool
	missing  map[model.DisplayID]bool
	failures int
	stopped  string
	// limited holds, by limitKey, the backends whose start was abandoned in the period, with
	// the time their limit ends (zero: the period's end), because the
	// rejection that proved it went with the deleted session. abandoned
	// counts the abandons per task, which bounds the retries.
	limited   map[string]time.Time
	abandoned map[model.DisplayID]int
	// signedOut marks the limited backends that are limited because their
	// sign-in failed, not because of the usage limit. It only changes the
	// wording: both are skipped until the period ends.
	signedOut map[string]bool
	// last is the session started most recently in the period, whose first
	// turn is checked on the next tick before it counts as a success.
	last *started
}

type started struct {
	sessionID string
	task      model.DisplayID
	backend   string
	// runnerID is the machine it runs on.
	runnerID string
}

// limitKey names a backend on a machine. Usage limits and the sign-in belong to
// the account that is signed in there.
func limitKey(runnerID, backend string) string {
	if runnerID == model.LocalRunnerID {
		return backend
	}
	return runnerID + "/" + backend
}

// New returns a scheduler. unavailable returns "" when agent sessions can be
// started and the reason otherwise.
func New(st Store, starter Starter, unavailable func() string, now func() time.Time) *Scheduler {
	return &Scheduler{
		st: st, starter: starter, unavailable: unavailable, now: now, repos: runner.Local{},
		wake: make(chan struct{}, 1),
	}
}

// SetSlotMutex coordinates slot allocation with auto resume.
func (s *Scheduler) SetSlotMutex(mu *sync.Mutex) { s.slots = mu }

// SetRepoReader replaces the reader that tells whether a task's repository is
// there; the default is the server's own machine. Call it before Run.
func (s *Scheduler) SetRepoReader(r runner.RepoReader) { s.repos = r }

// SetRemote sets what tells on which machine a task would start, and on which a
// session that is due for a resume goes on. Without it everything is on the
// server's own. Call it before Run.
func (s *Scheduler) SetRemote(place func(ctx context.Context, id model.DisplayID, backend string) (agent.StartPlace, error), resumePlace func(ctx context.Context, c model.AgentResumeCandidate) agent.StartPlace) {
	s.place, s.resumePlace = place, resumePlace
}

// SetSwitchNotifier sets the function called when a session starts on a
// backend after the first one. Call it before Run.
func (s *Scheduler) SetSwitchNotifier(f func(model.AutoStartSwitch)) { s.onSwitch = f }

// SetDefaultLanguage sets the language {language} stands for in a project
// without a refine language. Call it before Run.
func (s *Scheduler) SetDefaultLanguage(l string) { s.defaultLanguage = l }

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
		s.limited = map[string]time.Time{}
		s.abandoned = map[model.DisplayID]int{}
		s.signedOut = map[string]bool{}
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
// Outside the periods only the tasks released by a finished prerequisite start.
func (s *Scheduler) Tick(ctx context.Context) {
	s.tick.Lock()
	defer s.tick.Unlock()
	if s.slots != nil {
		s.slots.Lock()
		defer s.slots.Unlock()
	}
	for ctx.Err() == nil {
		// Read on every round: a failed start may take half a minute, and the
		// owner may turn auto start off or the window may end meanwhile.
		cfg, err := s.st.AutoStartSettings(ctx)
		if err != nil {
			slog.Error("auto start: read settings", "err", err)
			return
		}
		start, end, ok, over, err := s.governing(ctx, cfg, s.now(), true)
		if err != nil {
			slog.Error("auto start: read override", "err", err)
			return
		}
		outside := !ok && over == nil && cfg.Enabled
		if outside {
			start, end = gapPeriod(cfg.Windows, s.now())
			if ok, err = s.gapWork(ctx, start); err != nil {
				slog.Error("auto start: list released tasks", "err", err)
				return
			}
		}
		if !ok || s.unavailable() != "" || s.enter(start) != "" {
			return
		}
		chain := cfg.Chain()
		lim, err := s.limits(ctx, model.LocalRunnerID, chain, start, end)
		if err != nil {
			slog.Error("auto start: read rate limit", "err", err)
			return
		}
		// The limits of other machines are looked at with the tasks.
		if firstFree(chain, lim) < 0 && s.place == nil {
			// Not sticky: a limit that resets inside the period frees its
			// backend again, which the next tick sees.
			slog.Info("auto start: every backend is at its usage limit")
			return
		}
		working, err := s.st.WorkingAgentSessions(ctx)
		if err != nil {
			slog.Error("auto start: count working sessions", "err", err)
			return
		}
		slots, err := s.st.RunnerSlots(ctx)
		if err != nil {
			slog.Error("auto start: read runner limits", "err", err)
			return
		}
		pending, err := s.pendingResumes(ctx, slots)
		if err != nil {
			slog.Error("auto start: count pending resumes", "err", err)
			return
		}
		if working+pending >= cfg.MaxWorking {
			return
		}
		if !s.checkLast(ctx, chain, start, end) {
			return
		}
		// A last start that was abandoned changes which backend is free.
		if lim, err = s.limits(ctx, model.LocalRunnerID, chain, start, end); err != nil {
			slog.Error("auto start: read rate limit", "err", err)
			return
		}
		c, ok := s.next(ctx, chain, lim, slots, start, end, outside)
		if !ok {
			return
		}
		if s.startOne(ctx, cfg, chain, start, end, c) {
			return
		}
	}
}

// pendingResumes counts the sessions a slot is kept for and takes their slots
// from those of their runners. One whose machine is away or full cannot use a
// slot yet.
func (s *Scheduler) pendingResumes(ctx context.Context, slots map[string]model.RunnerSlots) (int, error) {
	due, err := s.st.DueAgentResumes(ctx, s.now().Add(store.AgentResumeMargin))
	if err != nil {
		return 0, err
	}
	n := 0
	for _, c := range due {
		at := agent.StartPlace{RunnerID: model.LocalRunnerID}
		if s.resumePlace != nil {
			at = s.resumePlace(ctx, c)
		}
		r, known := slots[at.RunnerID]
		if at.Away != "" || r.Full() {
			continue
		}
		if known {
			r.Working++
			slots[at.RunnerID] = r
		}
		n++
	}
	return n, nil
}

// checkLast settles the session started last: a first turn that ended in an
// error, or a session that became failed without any result (it died after
// system/init), counts as a failed start. One that succeeded or is still
// going resets the count. It returns false when the tick should end (a store error, or
// the failure stopped the period).
func (s *Scheduler) checkLast(ctx context.Context, chain []model.AutoStartBackend, start, end time.Time) bool {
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
		if signin.Failure(detail) {
			// Checked before the usage limit text: the expired-login message
			// says "reached its time limit".
			s.signedOutFirstTurn(ctx, chain, start, end, *last, detail)
			return true
		}
		if s.abandon(ctx, chain, start, end, *last, detail) {
			return true
		}
		return !s.fail(ctx, last.task, detail)
	}
	s.mu.Lock()
	s.failures = 0
	s.mu.Unlock()
	return true
}

// signedOutFirstTurn handles a first turn that ended because the backend is
// not signed in. Like a usage limit it makes the backend unavailable for the
// period instead of counting as a failed start. With another backend left the
// session is abandoned and the task starts again there. Otherwise the session
// stays: its sign-in resume (auto resume design 4.10) continues it once the
// owner signs in, and no new start is wasted on the backend meanwhile.
func (s *Scheduler) signedOutFirstTurn(ctx context.Context, chain []model.AutoStartBackend, start, end time.Time, last started, detail string) {
	s.mu.Lock()
	n := s.abandoned[last.task]
	s.mu.Unlock()
	if len(chain) >= 2 && n < len(chain)-1 {
		body := "Auto start on " + backendLabel(last.backend) + " is not signed in, so the session was removed and the task is started again on the next backend."
		if _, err := s.st.AddComment(context.WithoutCancel(ctx), Actor, last.task, model.CreateCommentInput{Body: body}); err != nil {
			slog.Error("auto start: add abandon comment", "task", last.task.String(), "err", err)
		}
		err := s.starter.AbandonStart(context.WithoutCancel(ctx), Actor, last.sessionID)
		if err == nil {
			s.markSignedOut(last.runnerID, last.backend, last.task, true)
			slog.Info("auto start: abandoned a start that was not signed in", "task", last.task.String(), "backend", last.backend)
			return
		}
		slog.Warn("auto start: could not abandon the session", "task", last.task.String(), "session", last.sessionID, "err", err)
	}
	s.markSignedOut(last.runnerID, last.backend, last.task, false)
	slog.Info("auto start: backend is not signed in, waiting for sign-in", "task", last.task.String(), "backend", last.backend, "detail", detail)
}

// startSignedOut handles a Start that returned a sign-in error, before
// system/init, so that no session is left. The task is not counted as failed.
func (s *Scheduler) startSignedOut(ctx context.Context, chain []model.AutoStartBackend, runnerID, backend string, task model.DisplayID, startErr error) {
	s.mu.Lock()
	n := s.abandoned[task]
	s.mu.Unlock()
	retry := len(chain) >= 2 && n < len(chain)-1
	body := "Auto start on " + backendLabel(backend) + " is not signed in, so it is skipped until the period ends."
	if retry {
		body = "Auto start on " + backendLabel(backend) + " is not signed in, so the task is started again on the next backend."
	}
	if _, err := s.st.AddComment(context.WithoutCancel(ctx), Actor, task, model.CreateCommentInput{Body: body}); err != nil {
		slog.Error("auto start: add sign-in comment", "task", task.String(), "err", err)
	}
	s.markSignedOut(runnerID, backend, task, retry)
	slog.Info("auto start: start failed, backend is not signed in", "task", task.String(), "backend", backend, "retry", retry, "err", startErr)
}

// markSignedOut limits the backend to the period's end. The task is tried
// again (on the next backend) only when retry is set.
func (s *Scheduler) markSignedOut(runnerID, backend string, task model.DisplayID, retry bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.limited[limitKey(runnerID, backend)] = time.Time{}
	s.signedOut[limitKey(runnerID, backend)] = true
	if retry {
		s.abandoned[task]++
		delete(s.tried, task)
	}
}

// usageLimitText matches how the backends word a first turn that ended in the
// usage limit ("Claude usage limit reached|resets at 3pm", a Codex message).
var usageLimitText = regexp.MustCompile(`(?i)usage limit|rate limit|limit reached`)

// abandon undoes a start whose first turn hit the usage limit when another
// backend can take the task over, marks its backend limited and lets the task
// be tried again. It reports whether it did; false leaves the start to count
// as a failed one. Each task is abandoned at most once per extra backend.
func (s *Scheduler) abandon(ctx context.Context, chain []model.AutoStartBackend, start, end time.Time, last started, detail string) bool {
	s.mu.Lock()
	n := s.abandoned[last.task]
	s.mu.Unlock()
	if len(chain) < 2 || n >= len(chain)-1 {
		return false
	}
	found, until, err := s.st.AgentRateLimitRejectedUntil(ctx, start, last.runnerID, last.backend)
	if err != nil {
		slog.Error("auto start: read rate limit", "err", err)
		return false
	}
	if !found && !usageLimitText.MatchString(detail) {
		// A session that died without a result leaves no text to match, but the
		// plan usage may still show the backend as used up.
		lim, err := s.limits(ctx, last.runnerID, chain, start, end)
		if err != nil {
			slog.Error("auto start: read rate limit", "err", err)
			return false
		}
		t, ok := lim[last.backend]
		if !ok {
			return false
		}
		until = t
	}
	// The comment is written before the session goes: nothing else says why
	// the task was started twice.
	body := "Auto start on " + backendLabel(last.backend) + " hit its usage limit, so the session was removed and the task is started again on the next backend."
	if _, err := s.st.AddComment(context.WithoutCancel(ctx), Actor, last.task, model.CreateCommentInput{Body: body}); err != nil {
		slog.Error("auto start: add abandon comment", "task", last.task.String(), "err", err)
	}
	if err := s.starter.AbandonStart(context.WithoutCancel(ctx), Actor, last.sessionID); err != nil {
		slog.Warn("auto start: could not abandon the session", "task", last.task.String(), "session", last.sessionID, "err", err)
		return false
	}
	s.mu.Lock()
	s.limited[limitKey(last.runnerID, last.backend)] = until
	s.abandoned[last.task]++
	delete(s.tried, last.task)
	s.mu.Unlock()
	slog.Info("auto start: abandoned a start at the usage limit", "task", last.task.String(), "backend", last.backend)
	return true
}

// limits returns, for each backend of the chain that is at its usage limit on
// the machine, the time the limit ends. The sources: a rejected rate_limit_event since the
// period began, the latest plan usage with a window used up, and a start
// abandoned in this period. A limit without a known end lasts to the period's
// end, and one that has ended is no limit.
func (s *Scheduler) limits(ctx context.Context, runnerID string, chain []model.AutoStartBackend, start, end time.Time) (map[string]time.Time, error) {
	now := s.now()
	out := map[string]time.Time{}
	note := func(b string, until time.Time) {
		if until.IsZero() {
			until = end
		}
		if until.After(now) && until.After(out[b]) {
			out[b] = until
		}
	}
	for _, c := range chain {
		found, until, err := s.st.AgentRateLimitRejectedUntil(ctx, start, runnerID, c.Backend)
		if err != nil {
			return nil, err
		}
		if found {
			note(c.Backend, until)
		}
		rl, err := s.st.LatestAgentRateLimit(ctx, runnerID, c.Backend)
		if err != nil {
			return nil, err
		}
		for _, w := range []*model.RateLimitWindow{rl.FiveHour, rl.SevenDay} {
			if w != nil && w.Utilization >= 1 && w.ResetsAt.After(now) {
				note(c.Backend, w.ResetsAt)
			}
		}
		s.mu.Lock()
		if until, ok := s.limited[limitKey(runnerID, c.Backend)]; ok {
			note(c.Backend, until)
		}
		s.mu.Unlock()
	}
	return out, nil
}

// firstFree returns the index of the first backend of the chain that is not
// at its limit, or -1.
func firstFree(chain []model.AutoStartBackend, limited map[string]time.Time) int {
	for i, c := range chain {
		if _, ok := limited[c.Backend]; !ok {
			return i
		}
	}
	return -1
}

func backendLabel(b string) string {
	if b == model.AgentBackendCodex {
		return "Codex"
	}
	return "Claude Code"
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
	s.dropRelease(ctx, id)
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

// gapWork reports whether there is anything to do outside the windows: a
// released task, or a start of this period whose first turn is not judged yet.
// Without either the state of the last period is left alone.
func (s *Scheduler) gapWork(ctx context.Context, start time.Time) (bool, error) {
	s.mu.Lock()
	pending := s.last != nil && s.period.Equal(start)
	s.mu.Unlock()
	if pending {
		return true, nil
	}
	cands, err := s.st.ReleasedAutoStartCandidates(ctx)
	return len(cands) > 0, err
}

// dropRelease keeps a task whose start did not work out from being started
// again outside the windows, also after a restart.
func (s *Scheduler) dropRelease(ctx context.Context, id model.DisplayID) {
	if err := s.st.DropAutoStartRelease(context.WithoutCancel(ctx), id); err != nil {
		slog.Error("auto start: drop release", "task", id.String(), "err", err)
	}
}

// candidate is a task to start next: with which backend of the chain, and on
// which machine.
type candidate struct {
	model.AutoStartCandidate
	pick     int
	runnerID string
}

// next returns the first candidate not tried in this period that can start now.
// lim holds the backends at their limit on the server's own machine, slots the
// sessions of every runner. Outside the windows only released tasks are
// candidates.
func (s *Scheduler) next(ctx context.Context, chain []model.AutoStartBackend, lim map[string]time.Time, slots map[string]model.RunnerSlots, start, end time.Time, outside bool) (candidate, bool) {
	var cands []model.AutoStartCandidate
	var err error
	if outside {
		cands, err = s.st.ReleasedAutoStartCandidates(ctx)
	} else {
		cands, err = s.st.AutoStartCandidates(ctx, start)
	}
	if err != nil {
		slog.Error("auto start: list candidates", "err", err)
		return candidate{}, false
	}
	for _, c := range cands {
		s.mu.Lock()
		tried := s.tried[c.DisplayID]
		s.mu.Unlock()
		if tried {
			continue
		}
		pick, runnerID, why := s.placeFor(ctx, chain, lim, slots, start, end, c)
		s.mu.Lock()
		if why == "" && pick >= 0 {
			s.tried[c.DisplayID] = true
			s.mu.Unlock()
			return candidate{AutoStartCandidate: c, pick: pick, runnerID: runnerID}, true
		}
		// Not marked tried: the directory or the machine may come back, or a
		// slot become free, within the period.
		first := why != "" && !s.missing[c.DisplayID]
		if first {
			// Logged once per period, not on every tick.
			s.missing[c.DisplayID] = true
		}
		s.mu.Unlock()
		if first {
			slog.Info("auto start: skip task", "task", c.DisplayID.String(), "reason", why)
		}
	}
	return candidate{}, false
}

// placeFor returns the first backend of the chain that is free on the machine
// the task would start on, and that machine. A pick below 0 means that they are
// all at their limit, and why is set when the task cannot start there now.
func (s *Scheduler) placeFor(ctx context.Context, chain []model.AutoStartBackend, lim map[string]time.Time, slots map[string]model.RunnerSlots, start, end time.Time, c model.AutoStartCandidate) (pick int, runnerID, why string) {
	full := func(id string) string {
		if r := slots[id]; r.Full() {
			return fmt.Sprintf("runner %s is full: %d of %d sessions are working", r.Name, r.Working, r.Max)
		}
		return ""
	}
	for i := range chain {
		if s.place == nil {
			break
		}
		p, err := s.place(ctx, c.DisplayID, chain[i].Backend)
		if err != nil {
			return -1, "", err.Error()
		}
		if p.Away != "" {
			return -1, "", p.Away
		}
		if !p.Remote {
			break
		}
		if why := full(p.RunnerID); why != "" {
			return -1, "", why
		}
		over, err := s.limits(ctx, p.RunnerID, chain[i:i+1], start, end)
		if err != nil {
			return -1, "", err.Error()
		}
		if len(over) == 0 {
			return i, p.RunnerID, ""
		}
		if i == len(chain)-1 {
			return -1, "", ""
		}
	}
	if why := full(model.LocalRunnerID); why != "" {
		return -1, "", why
	}
	if pick = firstFree(chain, lim); pick < 0 {
		return pick, "", ""
	}
	if s.repos.CheckDir(ctx, c.RepoPath) != nil {
		return -1, "", "the repository is not a directory: " + c.RepoPath
	}
	return pick, model.LocalRunnerID, ""
}

// startOne starts the candidate and reports whether that ends the tick: a
// session was started, or its runner turned out to be full.
func (s *Scheduler) startOne(ctx context.Context, cfg model.AutoStartSettings, chain []model.AutoStartBackend, start, end time.Time, c candidate) bool {
	b := chain[c.pick]
	// The same order as the Start agent dialog: the project's template, the
	// server's, then the built-in one.
	tmpl := c.LaunchTemplate
	if tmpl == "" {
		var err error
		if tmpl, err = s.st.LaunchTemplate(ctx); err != nil {
			slog.Error("auto start: read launch template", "err", err)
		}
	}
	if tmpl == "" {
		tmpl = model.DefaultLaunchTemplate
	}
	in := agent.StartInput{
		Prompt:         model.AppendWorkKindInstructions(renderPrompt(tmpl, c.AutoStartCandidate, cfg.AppURL, cmp.Or(c.Language, s.defaultLanguage)), c.WorkKindInstructions),
		Backend:        b.Backend,
		Model:          b.Model,
		Effort:         b.Effort,
		PermissionMode: b.PermissionMode,
		Trigger:        model.AgentTriggerSchedule,
		ReleasedBy:     c.ReleasedBy,

		WithinRunnerLimit: true,
	}
	sess, err := s.starter.Start(ctx, Actor, c.DisplayID, in)
	switch {
	case err == nil:
		s.mu.Lock()
		s.last = &started{sessionID: sess.ID, task: c.DisplayID, backend: b.Backend, runnerID: c.runnerID}
		s.mu.Unlock()
		slog.Info("auto start: started agent session", "task", c.DisplayID.String(), "session", sess.ID, "backend", b.Backend, "released_by", c.ReleasedBy)
		if c.pick > 0 {
			s.mu.Lock()
			signedOut := s.signedOut[limitKey(c.runnerID, chain[0].Backend)]
			s.mu.Unlock()
			s.announceSwitch(ctx, c.AutoStartCandidate, chain[0].Backend, b.Backend, signedOut)
		}
		return true
	case ctx.Err() != nil:
		// The server is shutting down; the task did nothing wrong.
		slog.Info("auto start: start cut short by shutdown", "task", c.DisplayID.String(), "err", err)
	case errors.Is(err, store.ErrRunnerFull):
		// The owner took the slot after it was looked at. The task keeps its
		// release and waits for the next one.
		slog.Info("auto start: wait for a slot", "task", c.DisplayID.String(), "reason", err)
		s.mu.Lock()
		delete(s.tried, c.DisplayID)
		s.mu.Unlock()
		return true
	case errors.Is(err, agent.ErrStartCanceled):
		// The owner did not want it any more. It stays marked tried.
		slog.Info("auto start: the start was canceled", "task", c.DisplayID.String())
		s.dropRelease(ctx, c.DisplayID)
	case errors.Is(err, store.ErrConflict):
		// The owner started it by hand meanwhile; it stays marked tried.
		slog.Info("auto start: skip task, a session is already being started", "task", c.DisplayID.String(), "err", err)
		s.dropRelease(ctx, c.DisplayID)
	default:
		slog.Info("auto start: start failed", "task", c.DisplayID.String(), "err", err)
		if signin.Failure(err.Error()) {
			s.startSignedOut(ctx, chain, c.runnerID, b.Backend, c.DisplayID, err)
			return false
		}
		if s.startLimited(ctx, chain, start, end, c.runnerID, b.Backend, c.DisplayID, err) {
			return false
		}
		s.fail(ctx, c.DisplayID, err.Error())
	}
	return false
}

// startLimited handles a Start that returned an error because the backend is
// at its usage limit, which claude can report before system/init so that no
// session is left for checkLast to judge. It marks the backend limited and lets
// the task be tried again on the next backend, and reports whether it did;
// false leaves the error to count as a failed start. Like abandon, it needs
// another backend and is bounded per task.
func (s *Scheduler) startLimited(ctx context.Context, chain []model.AutoStartBackend, start, end time.Time, runnerID, backend string, task model.DisplayID, startErr error) bool {
	s.mu.Lock()
	n := s.abandoned[task]
	s.mu.Unlock()
	if len(chain) < 2 || n >= len(chain)-1 {
		return false
	}
	var until time.Time
	if !usageLimitText.MatchString(startErr.Error()) {
		lim, err := s.limits(ctx, runnerID, chain, start, end)
		if err != nil {
			slog.Error("auto start: read rate limit", "err", err)
			return false
		}
		t, ok := lim[backend]
		if !ok {
			return false
		}
		until = t
	}
	s.mu.Lock()
	s.limited[limitKey(runnerID, backend)] = until
	s.abandoned[task]++
	delete(s.tried, task)
	s.mu.Unlock()
	slog.Info("auto start: start hit the usage limit", "task", task.String(), "backend", backend, "err", startErr)
	return true
}

// announceSwitch comments on the task and notifies the owner that a session
// started on a lower priority backend.
func (s *Scheduler) announceSwitch(ctx context.Context, c model.AutoStartCandidate, from, to string, signedOut bool) {
	why := " is at its usage limit."
	if signedOut {
		why = " is not signed in."
	}
	body := "Auto start used " + backendLabel(to) + " because " + backendLabel(from) + why
	if _, err := s.st.AddComment(context.WithoutCancel(ctx), Actor, c.DisplayID, model.CreateCommentInput{Body: body}); err != nil {
		slog.Error("auto start: add switch comment", "task", c.DisplayID.String(), "err", err)
	}
	if s.onSwitch != nil {
		s.onSwitch(model.AutoStartSwitch{DisplayID: c.DisplayID.String(), ProjectPrefix: c.Prefix, Title: c.Title, From: from, To: to, SignedOut: signedOut})
	}
}

var placeholder = regexp.MustCompile(`\{(id|title|url|language)\}`)

// renderPrompt fills the template as the web launch template does: in one
// pass, so a title that contains "{id}" is kept as written.
func renderPrompt(template string, c model.AutoStartCandidate, appURL, language string) string {
	id := c.DisplayID.String()
	values := map[string]string{
		"id":       id,
		"title":    c.Title,
		"url":      strings.TrimSuffix(appURL, "/") + "/p/" + c.Prefix + "/tasks/" + id,
		"language": language,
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
	slots, err := s.st.RunnerSlots(ctx)
	if err != nil {
		return model.AutoStartStatus{}, err
	}
	pending, err := s.pendingResumes(ctx, slots)
	if err != nil {
		return model.AutoStartStatus{}, err
	}
	reserved := min(pending, max(0, cfg.MaxWorking-working))
	out := model.AutoStartStatus{State: model.AutoStartOff, Working: working, Reserved: reserved, MaxWorking: cfg.MaxWorking}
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
		// A limit hit since the last tick shows before the next one runs.
		// The screens show one machine's usage next to this backend, so both
		// have to be about the same machine.
		runnerID, err := s.st.UsageRunner(ctx)
		if err != nil {
			return model.AutoStartStatus{}, err
		}
		chain := cfg.Chain()
		lim, err := s.limits(ctx, runnerID, chain, start, end)
		if err != nil {
			return model.AutoStartStatus{}, err
		}
		switch pick := firstFree(chain, lim); {
		case pick < 0:
			stopped = reasonUsageLimit
			s.mu.Lock()
			all := true
			for b := range lim {
				all = all && s.signedOut[limitKey(runnerID, b)]
			}
			s.mu.Unlock()
			if all {
				stopped = reasonSignedOut
			}
			// The earliest reset is when a start can happen again.
			first := end
			for _, t := range lim {
				if t.Before(first) {
					first = t
				}
			}
			out.Until = &first
		case pick > 0:
			out.Backend = chain[pick].Backend
			s.mu.Lock()
			signedOut := s.period.Equal(start) && s.signedOut[limitKey(runnerID, chain[0].Backend)]
			s.mu.Unlock()
			why := " " + reasonUsageLimit
			if signedOut {
				why = " is " + reasonSignedOut
			}
			out.Reason = backendLabel(chain[0].Backend) + why + ", using " + backendLabel(out.Backend)
		default:
			out.Backend = chain[0].Backend
		}
	}
	out.State = model.AutoStartActive
	if stopped != "" {
		out.State, out.Reason = model.AutoStartStopped, stopped
	}
	return out, nil
}
