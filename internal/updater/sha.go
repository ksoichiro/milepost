package updater

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// MainSHA resolves main in repo to its commit SHA and subject line.
func MainSHA(ctx context.Context, repo string) (sha, subject string, err error) {
	out, err := git(ctx, repo, "log", "-1", "--format=%H%x00%s", "main")
	if err != nil {
		return "", "", err
	}
	sha, subject, _ = strings.Cut(strings.TrimSpace(out), "\x00")
	return sha, subject, nil
}

// OnMain reports whether sha is a commit reachable from main.
func OnMain(ctx context.Context, repo, sha string) (bool, error) {
	if !validSHA(sha) {
		return false, nil
	}
	cmd := exec.CommandContext(ctx, "git", "-C", repo, "merge-base", "--is-ancestor", sha, "main")
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	// Exit 1 is "not an ancestor", 128 an unknown object. Both mean no.
	if ee, ok := err.(*exec.ExitError); ok && (ee.ExitCode() == 1 || ee.ExitCode() == 128) {
		return false, nil
	}
	return false, err
}

// validSHA keeps an option-looking value from reaching git as an argument.
func validSHA(s string) bool {
	if len(s) < 7 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !strings.ContainsRune("0123456789abcdef", c) {
			return false
		}
	}
	return true
}

func git(ctx context.Context, repo string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...).Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", args[0], err)
	}
	return string(out), nil
}
