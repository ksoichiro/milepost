package prwatch

import "github.com/ksoichiro/fuda/internal/model"

// Action is one reaction fuda takes to a new reading of a pull request.
type Action int

const (
	ActRerun Action = iota + 1
	ActRequestFix
	ActReportPassed
	ActRequestResolve
	ActAttentionCI
	ActAttentionConflict
)

// maxRequests caps how many times fuda asks an agent to fix CI or resolve a
// conflict before it gives up and asks the owner.
const maxRequests = 2

// Input is one new reading with what Decide needs to compare it to.
type Input struct {
	Prev      *model.PRCheck // nil: first reading
	Cur       model.PRCheck
	Reaction  model.PRReaction
	TurnEnded bool // the session holds a turn result after Reaction.ResolveRequestedAt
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
