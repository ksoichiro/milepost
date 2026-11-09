package updater

import (
	"context"
	"fmt"
	"os/exec"
	"strings"
)

// CheckResult is what Check found.
type CheckResult struct {
	// SHA and Subject describe local main after the check.
	SHA     string
	Subject string
	// Advanced is true when local main moved to origin/main.
	Advanced bool
	// Message explains a main that did not move, or says it is current.
	Message string
}

// Check fetches origin in repo and brings the local main branch up to
// origin/main when that is a fast-forward. An update builds the local main,
// and nothing else moves it on a machine that is used from a remote device.
// A main that cannot be advanced (local commits that are not on origin, or a
// divergence) is left alone and explained in Message, not treated as an error:
// the owner may be updating to a main that was merged locally.
func Check(ctx context.Context, repo string) (CheckResult, error) {
	if out, err := runGit(ctx, repo, "fetch", "origin"); err != nil {
		return CheckResult{}, fmt.Errorf("git fetch origin: %w: %s", err, out)
	}
	var res CheckResult
	switch {
	case isAncestor(ctx, repo, "origin/main", "main"):
		same, _ := runGit(ctx, repo, "rev-parse", "origin/main", "main")
		if lines := strings.Fields(same); len(lines) == 2 && lines[0] == lines[1] {
			res.Message = "main is already up to date"
		} else {
			res.Message = "local main has commits that are not on origin/main"
		}
	case isAncestor(ctx, repo, "main", "origin/main"):
		if err := fastForward(ctx, repo); err != nil {
			return CheckResult{}, err
		}
		res.Advanced = true
	default:
		res.Message = "local main and origin/main have diverged, so main was not moved"
	}
	sha, subject, err := MainSHA(ctx, repo)
	if err != nil {
		return CheckResult{}, err
	}
	res.SHA, res.Subject = sha, subject
	return res, nil
}

// fastForward moves local main to origin/main. When main is checked out in
// repo the working tree moves with it (git refuses if local changes are in
// the way); otherwise only the branch ref moves.
func fastForward(ctx context.Context, repo string) error {
	branch, _ := runGit(ctx, repo, "symbolic-ref", "--short", "-q", "HEAD")
	var args []string
	if strings.TrimSpace(branch) == "main" {
		args = []string{"merge", "--ff-only", "origin/main"}
	} else {
		args = []string{"branch", "-f", "main", "origin/main"}
	}
	if out, err := runGit(ctx, repo, args...); err != nil {
		return fmt.Errorf("git %s: %w: %s", args[0], err, strings.TrimSpace(out))
	}
	return nil
}

func isAncestor(ctx context.Context, repo, a, b string) bool {
	return exec.CommandContext(ctx, "git", "-C", repo, "merge-base", "--is-ancestor", a, b).Run() == nil
}

func runGit(ctx context.Context, repo string, args ...string) (string, error) {
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", repo}, args...)...).CombinedOutput()
	return string(out), err
}
