// Package signin recognizes the text claude and codex print when they are not
// signed in or the login expired. Refine and agent sessions share it, so both
// word the same failure the same way.
package signin

import "strings"

// Expired reports whether a lower-cased claude result says the login failed or
// expired, as opposed to the plain "Not logged in". The expired text contains
// "limit" ("reached its time limit"), so callers must test it before any usage
// limit pattern.
func Expired(lower string) bool {
	return strings.Contains(lower, "failed to authenticate") ||
		strings.Contains(lower, "claude auth login") ||
		strings.Contains(lower, "setup-token")
}

// Failure reports whether the text of an error result says the backend is not
// signed in: an expired or missing claude login, or a Codex 401. Matching is
// case-insensitive.
func Failure(text string) bool {
	lower := strings.ToLower(text)
	return Expired(lower) ||
		strings.Contains(lower, "not logged in") ||
		strings.Contains(lower, "401 unauthorized")
}
