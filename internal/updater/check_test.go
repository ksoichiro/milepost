package updater

import (
	"context"
	"os/exec"
	"strings"
	"testing"
)

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	full := append([]string{"-C", dir, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)
	out, err := exec.Command("git", full...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// remotePair returns a bare origin and a clone of it whose main is checked out.
func remotePair(t *testing.T) (origin, clone string) {
	t.Helper()
	origin, seed, clone := t.TempDir(), t.TempDir(), t.TempDir()
	gitT(t, origin, "init", "-q", "--bare", "-b", "main")
	gitT(t, seed, "init", "-q", "-b", "main")
	gitT(t, seed, "commit", "-q", "--allow-empty", "-m", "first")
	gitT(t, seed, "push", "-q", origin, "main")
	if out, err := exec.Command("git", "clone", "-q", origin, clone).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	return origin, clone
}

func pushCommit(t *testing.T, origin, msg string) string {
	t.Helper()
	work := t.TempDir()
	if out, err := exec.Command("git", "clone", "-q", origin, work).CombinedOutput(); err != nil {
		t.Fatalf("clone: %v\n%s", err, out)
	}
	gitT(t, work, "commit", "-q", "--allow-empty", "-m", msg)
	gitT(t, work, "push", "-q", "origin", "main")
	return gitT(t, work, "rev-parse", "HEAD")
}

func TestCheckAdvancesCheckedOutMain(t *testing.T) {
	t.Parallel()
	origin, clone := remotePair(t)
	want := pushCommit(t, origin, "second")
	res, err := Check(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Advanced || res.SHA != want || res.Subject != "second" {
		t.Errorf("result = %+v, want advanced to %s", res, want)
	}
	if got := gitT(t, clone, "rev-parse", "HEAD"); got != want {
		t.Errorf("working tree HEAD = %s, want %s", got, want)
	}
}

func TestCheckAdvancesMainWhenAnotherBranchIsCheckedOut(t *testing.T) {
	t.Parallel()
	origin, clone := remotePair(t)
	gitT(t, clone, "checkout", "-q", "-b", "work")
	want := pushCommit(t, origin, "second")
	res, err := Check(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Advanced || res.SHA != want {
		t.Errorf("result = %+v", res)
	}
	if branch := gitT(t, clone, "branch", "--show-current"); branch != "work" {
		t.Errorf("checked-out branch = %s, want work (untouched)", branch)
	}
}

func TestCheckUpToDate(t *testing.T) {
	t.Parallel()
	_, clone := remotePair(t)
	res, err := Check(context.Background(), clone)
	if err != nil || res.Advanced || !strings.Contains(res.Message, "up to date") {
		t.Errorf("result = %+v, %v", res, err)
	}
}

// A main with local commits (merged locally, not pushed) is the one to build,
// so the check must leave it as it is and say so.
func TestCheckLeavesLocalCommits(t *testing.T) {
	t.Parallel()
	_, clone := remotePair(t)
	gitT(t, clone, "commit", "-q", "--allow-empty", "-m", "local only")
	local := gitT(t, clone, "rev-parse", "HEAD")
	res, err := Check(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if res.Advanced || res.SHA != local || !strings.Contains(res.Message, "not on origin/main") {
		t.Errorf("result = %+v", res)
	}
}

func TestCheckDivergedMainIsNotMoved(t *testing.T) {
	t.Parallel()
	origin, clone := remotePair(t)
	gitT(t, clone, "commit", "-q", "--allow-empty", "-m", "local only")
	local := gitT(t, clone, "rev-parse", "HEAD")
	pushCommit(t, origin, "remote only")
	res, err := Check(context.Background(), clone)
	if err != nil {
		t.Fatal(err)
	}
	if res.Advanced || res.SHA != local || !strings.Contains(res.Message, "diverged") {
		t.Errorf("result = %+v", res)
	}
}

func TestCheckFetchFailureIsAnError(t *testing.T) {
	t.Parallel()
	_, clone := remotePair(t)
	gitT(t, clone, "remote", "set-url", "origin", "/nonexistent/path/repo.git")
	if _, err := Check(context.Background(), clone); err == nil || !strings.Contains(err.Error(), "git fetch origin") {
		t.Errorf("err = %v, want a fetch error", err)
	}
}
