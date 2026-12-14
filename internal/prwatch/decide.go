package prwatch

import "github.com/ksoichiro/milepost/internal/model"

// Action is one reaction milepost takes to a new reading of a pull request.
type Action int

const (
	ActRerun Action = iota + 1
	ActRequestFix
	ActReportPassed
	ActRequestResolve
	ActAttentionCI
	ActAttentionConflict
	// ActAttentionCINoPush asks the owner because the agent's turn after a fix
	// request ended without a push.
	ActAttentionCINoPush
)

// maxRequests caps how many times milepost asks an agent to fix CI or resolve a
// conflict before it gives up and asks the owner.
const maxRequests = 2

// Input is one new reading with what Decide needs to compare it to.
type Input struct {
	Prev      *model.PRCheck // nil: first reading
	Cur       model.PRCheck
	Reaction  model.PRReaction
	TurnEnded bool // the session holds a turn result after Reaction.ResolveRequestedAt
	// FixTurnEnded is TurnEnded for Reaction.FixRequestedAt.
	FixTurnEnded bool
}

// effectiveChecks treats a failing rollup with checks still running as
// pending: it is not a CI completion, and `gh run rerun` refuses runs that
// are in progress.
func effectiveChecks(c model.PRCheck) string {
	if c.Checks == model.PRChecksFailing && c.Running {
		return model.PRChecksPending
	}
	return c.Checks
}

// Decide returns the actions for one new reading and the reaction state to
// store after them (before the actions' own bookkeeping, done by the caller).
func Decide(in Input) (acts []Action, next model.PRReaction) {
	next = in.Reaction
	cur := in.Cur
	if cur.State != model.PRStateOpen || cur.IsDraft {
		return nil, next
	}
	fresh := in.Prev == nil || in.Prev.IsDraft

	curChecks := effectiveChecks(cur)
	ciChanged := fresh
	prevChecks := ""
	if in.Prev != nil {
		prevChecks = effectiveChecks(*in.Prev)
		// Readings stored before head commits were read have no head; they
		// count as the same head rather than as a push.
		headChanged := in.Prev.HeadSHA != "" && in.Prev.HeadSHA != cur.HeadSHA
		ciChanged = ciChanged || prevChecks != curChecks || headChanged
	}
	switch {
	case ciChanged && curChecks == model.PRChecksFailing:
		switch {
		case next.RerunSHA != cur.HeadSHA && len(cur.FailedRuns) > 0:
			acts = append(acts, ActRerun)
			next.RerunSHA = cur.HeadSHA
		case next.FixRequests < maxRequests:
			acts = append(acts, ActRequestFix)
			next.FixRequests++
		default:
			acts = append(acts, ActAttentionCI)
		}
	case ciChanged && curChecks == model.PRChecksPassing && !fresh &&
		(prevChecks == model.PRChecksPending || prevChecks == model.PRChecksFailing):
		acts = append(acts, ActReportPassed)
		next.FixRequests = 0
	}

	acts, next = decideStaleFix(in, curChecks, acts, next)

	switch cur.Mergeable {
	case model.PRMergeable:
		next.ResolveRequests = 0
		next.ResolveRequestedAt = nil
		next.ResolveHead = ""
		next.StaleConflictReads = 0
	case model.PRConflicting:
		acts, next = decideConflict(in, acts, next)
	}
	return acts, next
}

// decideStaleFix watches the outcome of the last fix request. A new head or
// CI no longer failing is the outcome, and the record ends. A reading of the
// same head still failing after the agent's turn ended means the agent did not
// push; as with conflicts, two such readings in a row ask the owner. It
// leaves alone a reading that already produced an action: that one is the
// usual cycle of 4.1 for a change of CI.
func decideStaleFix(in Input, curChecks string, acts []Action, next model.PRReaction) ([]Action, model.PRReaction) {
	if next.FixRequestedAt == nil {
		return acts, next
	}
	if in.Cur.HeadSHA != next.FixHead || curChecks == model.PRChecksPassing || curChecks == model.PRChecksNone {
		next.FixRequestedAt, next.FixHead, next.StaleFixReads = nil, "", 0
		return acts, next
	}
	if curChecks != model.PRChecksFailing || !in.FixTurnEnded || len(acts) > 0 {
		return acts, next
	}
	next.StaleFixReads++
	if next.StaleFixReads < 2 {
		return acts, next
	}
	return append(acts, ActAttentionCINoPush), next
}

func decideConflict(in Input, acts []Action, next model.PRReaction) ([]Action, model.PRReaction) {
	head := in.Cur.HeadSHA
	if next.ResolveRequestedAt == nil {
		if next.ResolveRequests < maxRequests {
			next.ResolveRequests++
			next.ResolveHead = head
			return append(acts, ActRequestResolve), next
		}
		return append(acts, ActAttentionConflict), next
	}
	headChanged := head != next.ResolveHead
	if !in.TurnEnded && !headChanged {
		return acts, next
	}
	next.StaleConflictReads++
	if next.StaleConflictReads < 2 {
		return acts, next
	}
	if headChanged && next.ResolveRequests < maxRequests {
		next.ResolveRequests++
		next.ResolveHead = head
		next.StaleConflictReads = 0
		return append(acts, ActRequestResolve), next
	}
	return append(acts, ActAttentionConflict), next
}
