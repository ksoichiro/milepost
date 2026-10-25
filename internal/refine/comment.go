package refine

import (
	"strings"
	"unicode/utf8"
)

// maxDetailBytes keeps failure comments small: stderr can be large and the
// comment is stored and may leave the machine through webhooks.
const maxDetailBytes = 2048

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
	return s + "\n\n```\n" + truncateUTF8(e.Detail, maxDetailBytes) + "\n```"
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
