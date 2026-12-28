package prwatch

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/ksoichiro/milepost/internal/agent"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// Sender sends a message to an agent session, resuming it when it is
// stopped. agent.Manager is one.
type Sender interface {
	Send(ctx context.Context, sessionID, text string, imageIDs []string) error
}

// holdFor is how long an outstanding fix or resolve request keeps its pull
// request watched past the watch window, so the outcome of a long agent turn
// is still seen.
const holdFor = 24 * time.Hour

// EnableReactions makes the watcher react to the readings of pull requests
// that agent sessions own: rerun failed CI, ask the agent to fix CI or
// resolve conflicts, report passing CI, and ask the owner when that does not
// help. Without it the watcher only records. Call it before Run.
func (w *Watcher) EnableReactions(s Sender, r agent.PRRerunner) {
	w.sender, w.rerunner = s, r
}

// storedReading is the reading as recorded: a failing rollup with checks
// still running is stored as pending, so that the next reading compares
// against what Decide saw.
func storedReading(c model.PRCheck) model.PRCheck {
	c.Checks = effectiveChecks(c)
	return c
}

// previousReading is the stored reading of pr, or nil when it was never
// checked.
func previousReading(pr model.PullRequest) *model.PRCheck {
	if pr.State == nil {
		return nil
	}
	p := &model.PRCheck{State: *pr.State, IsDraft: pr.IsDraft, HeadSHA: pr.HeadSHA}
	if pr.Checks != nil {
		p.Checks = *pr.Checks
	}
	if pr.Mergeable != nil {
		p.Mergeable = *pr.Mergeable
	}
	return p
}

// settled reports whether nothing about the reading needs the agent, so an
// outstanding request no longer holds the watch.
func settled(c model.PRCheck) bool {
	ch := effectiveChecks(c)
	return (ch == model.PRChecksPassing || ch == model.PRChecksNone) && c.Mergeable == model.PRMergeable
}

// react runs after reading c of pr was recorded; pr holds the reading and
// reaction state from before. Errors are logged, never returned: gh or the
// agent may be unavailable, and the next reading tries again.
func (w *Watcher) react(ctx context.Context, pr model.PullRequest, c model.PRCheck, rerunner agent.PRRerunner) {
	if c.State == model.PRStateMerged && (pr.State == nil || *pr.State != model.PRStateMerged) {
		if err := w.st.RestartSiblingPullRequestWatches(ctx, pr.TaskID, pr.ID); err != nil {
			w.warn("restart sibling pull request watches", pr, err)
		}
	}
	if c.State != model.PRStateOpen {
		// Merged or closed is final; recording it ended the hold already.
		return
	}
	owner, closed, err := w.st.PullRequestOwner(ctx, pr.ID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			w.warn("find pull request owner", pr, err)
		}
		return
	}
	if owner == nil || closed || owner.Attention != "" {
		if owner == nil || closed {
			// Nobody is left to answer an outstanding request.
			w.releaseHold(ctx, pr)
		}
		return
	}

	in := Input{Prev: previousReading(pr), Cur: c, Reaction: pr.Reaction}
	if at := pr.Reaction.ResolveRequestedAt; at != nil {
		if in.TurnEnded, err = w.st.AgentTurnEndedAfter(ctx, owner.ID, *at); err != nil {
			w.warn("read agent turn end", pr, err)
			return
		}
	}
	if at := pr.Reaction.FixRequestedAt; at != nil {
		if in.FixTurnEnded, err = w.st.AgentTurnEndedAfter(ctx, owner.ID, *at); err != nil {
			w.warn("read agent turn end", pr, err)
			return
		}
	}
	acts, next := Decide(in)
	now := w.now()
	fix := func() bool {
		// Recorded here rather than in Decide because the rerun that found
		// nothing to rerun also ends in a fix request.
		next.FixRequestedAt, next.FixHead, next.StaleFixReads = &now, c.HeadSHA, 0
		return w.request(ctx, owner.ID, pr, fixMessage(pr.URL), model.AttentionCIFailing,
			func(err error) string { return unreachableFixComment(pr.URL, err) }, &next, now)
	}
	marked := false
	for _, a := range acts {
		if marked {
			// The owner has been asked; the agent gets nothing more.
			break
		}
		switch a {
		case ActRerun:
			if w.rerun(ctx, rerunner, pr, c, now) {
				continue
			}
			// Nothing was rerun, so this reading is handled as if there had
			// been nothing to rerun. RerunSHA stays set: the same head is not
			// tried again.
			if next.FixRequests < maxRequests {
				next.FixRequests++
				marked = !fix()
			} else {
				w.attention(ctx, owner.ID, pr, model.AttentionCIFailing, ciAttentionComment(pr.URL, next.FixRequests), &next)
				marked = true
			}
		case ActRequestFix:
			marked = !fix()
		case ActRequestResolve:
			next.ResolveRequestedAt = &now
			marked = !w.request(ctx, owner.ID, pr, resolveMessage(pr.URL, c.BaseRef), model.AttentionConflict,
				func(err error) string { return unreachableResolveComment(pr.URL, err) }, &next, now)
		case ActReportPassed:
			// Only informative: a lost report needs no one's action.
			if err := w.sender.Send(ctx, owner.ID, passedMessage(pr.URL), nil); err != nil {
				w.warn("send to agent session", pr, err)
			}
		case ActAttentionCI:
			w.attention(ctx, owner.ID, pr, model.AttentionCIFailing, ciAttentionComment(pr.URL, next.FixRequests), &next)
			marked = true
		case ActAttentionCINoPush:
			w.attention(ctx, owner.ID, pr, model.AttentionCIFailing, ciNoPushComment(pr.URL), &next)
			marked = true
		case ActAttentionConflict:
			w.attention(ctx, owner.ID, pr, model.AttentionConflict, conflictAttentionComment(pr.URL), &next)
			marked = true
		}
	}
	if settled(c) {
		next.HoldUntil = nil
	}
	if err := w.st.SavePullRequestReaction(ctx, pr.ID, next); err != nil {
		w.warn("save pull request reaction", pr, err)
	}
}

// rerun reruns the failed runs of reading c and reports whether that
// worked. After a rerun the reading is stored as pending: GitHub has moved
// the rollup to pending, and the rerun's result must read as a change even
// when it completes between two ticks.
func (w *Watcher) rerun(ctx context.Context, r agent.PRRerunner, pr model.PullRequest, c model.PRCheck, now time.Time) bool {
	rctx, cancel := context.WithTimeout(ctx, w.timeout)
	defer cancel()
	if err := r.Rerun(rctx, pr.URL, c.FailedRuns); err != nil {
		w.warn("rerun failed jobs", pr, err)
		return false
	}
	rec := storedReading(c)
	rec.Checks = model.PRChecksPending
	if err := w.st.RecordPullRequestCheck(ctx, pr.ID, rec, now); err != nil {
		w.warn("record pull request check", pr, err)
	}
	if _, err := w.st.RestartPullRequestWatch(ctx, pr.ID); err != nil {
		w.warn("restart pull request watch", pr, err)
	}
	return true
}

// request asks the agent to act and keeps the pull request watched until
// the outcome is seen. When the message cannot be delivered it asks the
// owner instead and reports false: the counters have advanced, and with no
// new reading milepost would never ask again.
func (w *Watcher) request(ctx context.Context, sessionID string, pr model.PullRequest, text, reason string,
	unreachable func(error) string, next *model.PRReaction, now time.Time) bool {
	if err := w.sender.Send(ctx, sessionID, text, nil); err != nil {
		w.warn("send to agent session", pr, err)
		w.attention(ctx, sessionID, pr, reason, unreachable(err), next)
		return false
	}
	on, err := w.st.RestartPullRequestWatch(ctx, pr.ID)
	if err != nil {
		w.warn("restart pull request watch", pr, err)
	}
	// With watching off nothing is watched, so nothing is held either.
	if on {
		hold := now.Add(holdFor)
		next.HoldUntil = &hold
	}
	return true
}

// attention gives up on the agent and asks the owner. Nothing is outstanding
// any more, so the hold ends.
func (w *Watcher) attention(ctx context.Context, sessionID string, pr model.PullRequest, reason, comment string, next *model.PRReaction) {
	if err := w.st.SetAgentAttention(ctx, sessionID, reason, comment); err != nil {
		w.warn("set agent attention", pr, err)
	}
	next.HoldUntil = nil
}

func (w *Watcher) releaseHold(ctx context.Context, pr model.PullRequest) {
	if pr.Reaction.HoldUntil == nil {
		return
	}
	r := pr.Reaction
	r.HoldUntil = nil
	if err := w.st.SavePullRequestReaction(ctx, pr.ID, r); err != nil {
		w.warn("save pull request reaction", pr, err)
	}
}

func (w *Watcher) warn(what string, pr model.PullRequest, err error) {
	if w.ctx.Err() == nil {
		slog.Warn(what, "url", pr.URL, "err", err)
	}
}
