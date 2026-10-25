package refine

import (
	"strings"
	"unicode/utf8"
)

// maxDetailBytes keeps failure comments small: stderr can be large and the
// comment is stored and may leave the machine through webhooks.
const maxDetailBytes = 2048

// maxReasonBytes bounds the one-line reason. Some reasons embed text from claude.
const maxReasonBytes = 512

// ProposalComment is the comment body that carries a proposal, readable
// without the web UI.
func ProposalComment(out Output) string {
	return "Refine proposal\n\n**Title:** " + out.Title + "\n\n" + out.Body
}

// FailureComment is the comment body for a failed run.
func FailureComment(e *Error) string {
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
