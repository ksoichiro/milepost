// Package prwatch keeps the GitHub status of recorded pull requests fresh.
package prwatch

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

const (
	// Interval is how often watched pull requests are checked.
	Interval = 30 * time.Second
	// checkTimeout bounds one gh call so a hung gh cannot stall the loop.
	checkTimeout = 20 * time.Second
)

// Watcher checks pull requests on GitHub and records what it sees.
type Watcher struct {
	ctx     context.Context
	st      *store.Store
	checker agent.PRChecker
	now     func() time.Time
	timeout time.Duration
	// sender and rerunner are set by EnableReactions before Run; nil sender
	// means reactions are off.
	sender   Sender
	rerunner agent.PRRerunner
	// client is nil without Remote Runners.
	client func(ctx context.Context, taskID string) (agent.PRClient, error)
	// merged is told the task of a pull request seen merged for the first time;
	// nil when nobody asked.
	merged func(taskID string)
	// ticked is the time of the last Tick, which only Tick uses.
	ticked time.Time

	mu   sync.Mutex
	busy map[string]bool
}

// New returns a Watcher. ctx bounds the background checks started by
// CheckSoon.
func New(ctx context.Context, st *store.Store, c agent.PRChecker, now func() time.Time) *Watcher {
	return &Watcher{ctx: ctx, st: st, checker: c, now: now, timeout: checkTimeout, busy: map[string]bool{}}
}

// SetClient sets what finds the gh of a task's project. A nil client stands for
// the server's own, and store.ErrUnavailable means that nobody can be asked
// now, which pauses the watch. Call it before Run.
func (w *Watcher) SetClient(f func(ctx context.Context, taskID string) (agent.PRClient, error)) {
	w.client = f
}

// OnMerged sets what is told the task of a pull request that is seen merged for
// the first time, also with reactions off. Call it before Run.
func (w *Watcher) OnMerged(f func(taskID string)) {
	w.merged = f
}

// clientFor returns what to ask about pr.
func (w *Watcher) clientFor(ctx context.Context, pr model.PullRequest) (agent.PRChecker, agent.PRRerunner, error) {
	if w.client != nil {
		c, err := w.client(ctx, pr.TaskID)
		if err != nil {
			return nil, nil, err
		}
		if c != nil {
			return c, c, nil
		}
	}
	return w.checker, w.rerunner, nil
}

// Run ticks every interval until the Watcher's context ends.
func (w *Watcher) Run(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-w.ctx.Done():
			return
		case <-t.C:
			w.Tick(w.ctx)
		}
	}
}

// Tick checks every watched pull request once, one after another so gh is
// not called in parallel within a tick. A pull request milepost reacts to may
// hold the tick for as long as Manager.Send waits for the agent's host to
// acknowledge the message.
func (w *Watcher) Tick(ctx context.Context) {
	now, last := w.now(), w.ticked
	w.ticked = now
	prs, err := w.st.ListWatchedPullRequests(ctx, now)
	if err != nil {
		slog.Warn("list watched pull requests", "err", err)
		return
	}
	for _, pr := range prs {
		if ctx.Err() != nil {
			return
		}
		if err := w.check(ctx, pr); errors.Is(err, store.ErrUnavailable) && !last.IsZero() {
			if err := w.st.PausePullRequestWatch(ctx, pr.ID, now.Sub(last)); err != nil && w.ctx.Err() == nil {
				slog.Warn("pause pull request watch", "url", pr.URL, "err", err)
			}
		}
	}
}

// CheckSoon checks one pull request in the background, so recording a pull
// request does not wait for gh.
func (w *Watcher) CheckSoon(prID string) {
	go func() {
		pr, err := w.st.GetPullRequest(w.ctx, prID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) && w.ctx.Err() == nil {
				slog.Warn("load pull request to check", "id", prID, "err", err)
			}
			return
		}
		_ = w.check(w.ctx, *pr)
	}()
}

// Refresh checks the pull requests the watcher is not already keeping fresh:
// not watching, not merged (final), and not checked in the last Interval.
// It waits for the checks and never fails, since gh may be unavailable. It
// does not wait for the reactions to the readings: a message to an agent can
// take seconds to be acknowledged, and a page load must not wait for it.
func (w *Watcher) Refresh(ctx context.Context, prs []model.PullRequest) {
	now := w.now()
	for _, pr := range prs {
		if pr.Watching || (pr.State != nil && *pr.State == model.PRStateMerged) {
			continue
		}
		if pr.CheckedAt != nil && now.Sub(*pr.CheckedAt) < Interval {
			continue
		}
		_ = w.checkThen(ctx, pr, true)
	}
}

// claim marks a pull request as being checked. Tick, CheckSoon and Refresh
// can reach the same pull request at once, and two overlapping reactions
// would both see the same previous reading and send the agent the same
// request twice. A check that finds the pull request busy is skipped: the
// one in flight records a reading just as fresh.
func (w *Watcher) claim(prID string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.busy[prID] {
		return false
	}
	w.busy[prID] = true
	return true
}

func (w *Watcher) release(prID string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	delete(w.busy, prID)
}

func (w *Watcher) check(ctx context.Context, pr model.PullRequest) error {
	return w.checkThen(ctx, pr, false)
}

// checkThen records a reading of pr and reacts to it, in the background when
// background is set. The pull request stays claimed until the reaction ends.
// It returns the error of the reading.
func (w *Watcher) checkThen(ctx context.Context, pr model.PullRequest, background bool) error {
	if !w.claim(pr.ID) {
		return nil
	}
	handedOff := false
	defer func() {
		if !handedOff {
			w.release(pr.ID)
		}
	}()
	if w.sender != nil {
		// Reactions compare with the stored reading and reaction state, which
		// a check that just finished may have changed since the caller
		// loaded pr.
		p, err := w.st.GetPullRequest(ctx, pr.ID)
		if err != nil {
			if !errors.Is(err, store.ErrNotFound) {
				w.warn("load pull request to check", pr, err)
			}
			return nil
		}
		pr = *p
	}
	cctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	checker, rerunner, err := w.clientFor(cctx, pr)
	var c model.PRCheck
	if err == nil {
		c, err = checker.Check(cctx, pr.URL)
	}
	switch {
	case errors.Is(err, store.ErrUnavailable):
		// Not worth a warning every 30 seconds until the runner is back.
		slog.Debug("check pull request", "url", pr.URL, "err", err)
	case errors.Is(err, store.ErrNotFound):
		// GitHub does not know it: nothing will change, so stop asking.
		if err := w.st.StopPullRequestWatch(ctx, pr.ID); err != nil && w.ctx.Err() == nil {
			slog.Warn("stop pull request watch", "url", pr.URL, "err", err)
		}
	case err != nil:
		slog.Warn("check pull request", "url", pr.URL, "err", err)
	default:
		if err := w.st.RecordPullRequestCheck(ctx, pr.ID, storedReading(c), w.now()); err != nil {
			if w.ctx.Err() == nil {
				slog.Warn("record pull request check", "url", pr.URL, "err", err)
			}
			return nil
		}
		if w.merged != nil && c.State == model.PRStateMerged && (pr.State == nil || *pr.State != model.PRStateMerged) {
			w.merged(pr.TaskID)
		}
		if w.sender == nil {
			return nil
		}
		// A reaction sends messages and advances counters that are saved
		// afterwards; a caller leaving halfway must not cut it short.
		if background {
			handedOff = true
			go func() {
				defer w.release(pr.ID)
				w.react(w.ctx, pr, c, rerunner)
			}()
			return nil
		}
		w.react(context.WithoutCancel(ctx), pr, c, rerunner)
	}
	return err
}
