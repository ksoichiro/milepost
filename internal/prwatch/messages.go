package prwatch

import "fmt"

// The messages milepost sends to an agent session start with "milepost:" so the
// agent (and the owner reading the Agent tab) can tell them from the owner's.

func fixMessage(url string) string {
	return fmt.Sprintf("milepost: CI is failing on %s (a rerun of the failed jobs failed too). "+
		"Look at gh pr checks and the failing logs, fix the cause, commit and push.", url)
}

func passedMessage(url string) string {
	return fmt.Sprintf("milepost: CI passed on %s. No action is needed unless something is left to do.", url)
}

func resolveMessage(url, base string) string {
	return fmt.Sprintf("milepost: %s conflicts with its base branch. Fetch and merge origin/%s (do not rebase), "+
		"resolve the conflicts, run the tests, commit and push.", url, base)
}

func ciAttentionComment(url string, attempts int) string {
	return fmt.Sprintf("milepost stopped asking the agent to fix CI on %s after %d attempts.", url, attempts)
}

func ciNoPushComment(url string) string {
	return fmt.Sprintf("milepost asked the agent to fix CI on %s, but its turn ended without a push and CI is still failing.", url)
}

func conflictAttentionComment(url string) string {
	return fmt.Sprintf("milepost stopped asking the agent to resolve the conflict on %s.", url)
}

func unreachableFixComment(url string, err error) string {
	return fmt.Sprintf("milepost could not reach the agent session to ask it to fix CI on %s: %v.", url, err)
}

func unreachableResolveComment(url string, err error) string {
	return fmt.Sprintf("milepost could not reach the agent session to ask it to resolve the conflict on %s: %v.", url, err)
}
