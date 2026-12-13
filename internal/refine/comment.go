package refine

import (
	"strings"
	"unicode/utf8"

	"github.com/ksoichiro/milepost/internal/model"
)

// stoppedReason is the comment of a run the owner stopped.
const stoppedReason = "Refine was stopped."

// maxDetailBytes keeps failure comments small: stderr can be large and the
// comment is stored and may leave the machine through webhooks.
const maxDetailBytes = 2048

// maxReasonBytes bounds the one-line reason. Some reasons embed text from claude.
const maxReasonBytes = 512

// ProposalComment is the comment body that carries a proposal, readable
// without the web UI. An objection comes first so it is read before the
// proposal.
func ProposalComment(out Output) string {
	s := "Refine proposal\n\n"
	if o := out.Objection; o != nil {
		// A multi-line reason (a list, say) starts its own paragraph. On the same
		// line only its first line would join the heading.
		sep := " "
		if strings.Contains(o.Reason, "\n") {
			sep = "\n\n"
		}
		s += "**Objection (" + o.Kind.Label() + "):**" + sep + o.Reason + "\n\n"
	}
	s += "**Title:** " + out.Title + "\n\n"
	if out.Label != "" {
		s += "**Label:** " + out.Label + "\n\n"
	}
	s += out.Body
	if out.Note != "" {
		s += "\n\n> Note: " + out.Note
	}
	if out.ModelInfo != "" {
		s += "\n\n> " + out.ModelInfo
	}
	return s
}

// FailureComment is the comment body for a failed run.
func FailureComment(e *Error) string {
	if e.Kind == model.RefineErrorCancelled {
		// The owner asked for it, so it is no failure.
		return stoppedReason
	}
	s := "Refine failed: " + e.Reason
	if e.Detail == "" {
		return s
	}
	detail := strings.TrimRight(truncateUTF8(e.Detail, maxDetailBytes), "\n")
	// The detail is stderr or model output and may hold backtick runs. A longer
	// fence keeps it from closing the block early.
	fence := strings.Repeat("`", max(3, longestRun(detail, '`')+1))
	return s + "\n\n" + fence + "\n" + detail + "\n" + fence
}

func longestRun(s string, c rune) int {
	best, cur := 0, 0
	for _, r := range s {
		if r == c {
			cur++
			best = max(best, cur)
		} else {
			cur = 0
		}
	}
	return best
}

func truncateUTF8(s string, max int) string {
	if len(s) <= max {
		return s
	}
	cut := max
	// Back up to the start of the rune that would be split.
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimRight(s[:cut], "\n")
}
