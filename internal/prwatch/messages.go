package prwatch

import "fmt"

// The messages fuda sends to an agent session start with "fuda:" so the
// agent (and the owner reading the Agent tab) can tell them from the owner's.

func fixMessage(url string) string {
	return fmt.Sprintf("fuda: CI is failing on %s (a rerun of the failed jobs failed too). "+
		"Look at gh pr checks and the failing logs, fix the cause, commit and push.", url)
}

func passedMessage(url string) string {
	return fmt.Sprintf("fuda: CI passed on %s. No action is needed unless something is left to do.", url)
}

func resolveMessage(url, base string) string {
	return fmt.Sprintf("fuda: %s conflicts with its base branch. Fetch and merge origin/%s (do not rebase), "+
		"resolve the conflicts, run the tests, commit and push.", url, base)
}

func ciAttentionComment(url string, attempts int) string {
	return fmt.Sprintf("fuda stopped asking the agent to fix CI on %s after %d attempts.", url, attempts)
}

func conflictAttentionComment(url string) string {
	return fmt.Sprintf("fuda stopped asking the agent to resolve the conflict on %s.", url)
}
