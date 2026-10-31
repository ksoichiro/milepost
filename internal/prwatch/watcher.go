// Package prwatch keeps the GitHub status of recorded pull requests fresh.
package prwatch

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/fuda/internal/agent"
	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/store"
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
}

// New returns a Watcher. ctx bounds the background checks started by
// CheckSoon.
func New(ctx context.Context, st *store.Store, c agent.PRChecker, now func() time.Time) *Watcher {
	return &Watcher{ctx: ctx, st: st, checker: c, now: now, timeout: checkTimeout}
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
// not called in parallel within a tick.
func (w *Watcher) Tick(ctx context.Context) {
	prs, err := w.st.ListWatchedPullRequests(ctx, w.now())
	if err != nil {
		slog.Warn("list watched pull requests", "err", err)
		return
	}
	for _, pr := range prs {
		if ctx.Err() != nil {
			return
		}
		w.check(ctx, pr)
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
		w.check(w.ctx, *pr)
	}()
}

// Refresh checks the pull requests the watcher is not already keeping fresh:
// not watching, not merged (final), and not checked in the last Interval.
// It waits for the checks and never fails, since gh may be unavailable.
func (w *Watcher) Refresh(ctx context.Context, prs []model.PullRequest) {
	now := w.now()
	for _, pr := range prs {
		if pr.Watching || (pr.State != nil && *pr.State == model.PRStateMerged) {
			continue
		}
		if pr.CheckedAt != nil && now.Sub(*pr.CheckedAt) < Interval {
			continue
		}
		w.check(ctx, pr)
	}
}

func (w *Watcher) check(ctx context.Context, pr model.PullRequest) {
	cctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	c, err := w.checker.Check(cctx, pr.URL)
	switch {
	case errors.Is(err, store.ErrNotFound):
		// GitHub does not know it: nothing will change, so stop asking.
		if err := w.st.StopPullRequestWatch(ctx, pr.ID); err != nil && w.ctx.Err() == nil {
			slog.Warn("stop pull request watch", "url", pr.URL, "err", err)
		}
	case err != nil:
		slog.Warn("check pull request", "url", pr.URL, "err", err)
	default:
		if err := w.st.RecordPullRequestCheck(ctx, pr.ID, c, w.now()); err != nil && w.ctx.Err() == nil {
			slog.Warn("record pull request check", "url", pr.URL, "err", err)
		}
	}
}
