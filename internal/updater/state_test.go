package updater

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestStatusRoundTrip(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	now := time.Now().UTC().Truncate(time.Second)
	want := Status{State: StateBuilding, SHA: "abc1234", StartedAt: &now}
	if err := WriteStatus(dir, want); err != nil {
		t.Fatal(err)
	}
	got := ReadStatus(dir)
	if got.State != StateBuilding || got.SHA != "abc1234" || !got.StartedAt.Equal(now) {
		t.Errorf("ReadStatus = %+v", got)
	}
}

func TestReadStatusMissingOrBrokenIsIdle(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if s := ReadStatus(dir); s.State != StateIdle {
		t.Errorf("missing = %+v", s)
	}
	if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if s := ReadStatus(dir); s.State != StateIdle {
		t.Errorf("broken = %+v", s)
	}
}

func TestWriteRequestBusy(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := WriteStatus(dir, Status{State: StateBuilding}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "abc1234"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("while building: %v, want ErrBusy", err)
	}
	if _, ok := ReadRequest(dir); ok {
		t.Error("a request was written while busy")
	}
	if err := WriteStatus(dir, Status{State: StateSucceeded}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "abc1234", RequestedBy: "me"}); err != nil {
		t.Fatal(err)
	}
	if err := WriteRequest(dir, Request{SHA: "def5678"}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second request: %v, want ErrBusy", err)
	}
	if req, ok := ReadRequest(dir); !ok || req.SHA != "abc1234" {
		t.Errorf("the first request was overwritten: %+v", req)
	}
}

func TestReadLogOnlyListedNames(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.MkdirAll(LogDir(dir), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(LogDir(dir), "20261109.log"), []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	if text, err := ReadLog(dir, "20261109"); err != nil || text != "hello" {
		t.Errorf("ReadLog = %q, %v", text, err)
	}
	for _, name := range []string{"../status", "/etc/passwd", "missing", ""} {
		if _, err := ReadLog(dir, name); !errors.Is(err, ErrNotFound) {
			t.Errorf("ReadLog(%q) = %v, want ErrNotFound", name, err)
		}
	}
}

func gitRepo(t *testing.T) (repo, mainSHA, sideSHA string) {
	t.Helper()
	repo = t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("init", "-q", "-b", "main")
	run("commit", "-q", "--allow-empty", "-m", "first")
	run("checkout", "-q", "-b", "side")
	run("commit", "-q", "--allow-empty", "-m", "side only")
	sideSHA = trim(run("rev-parse", "HEAD"))
	run("checkout", "-q", "main")
	mainSHA = trim(run("rev-parse", "HEAD"))
	return repo, mainSHA, sideSHA
}

func trim(s string) string {
	for len(s) > 0 && (s[len(s)-1] == '\n' || s[len(s)-1] == ' ') {
		s = s[:len(s)-1]
	}
	return s
}

func TestMainSHAAndOnMain(t *testing.T) {
	t.Parallel()
	repo, mainSHA, sideSHA := gitRepo(t)
	sha, subject, err := MainSHA(context.Background(), repo)
	if err != nil || sha != mainSHA || subject != "first" {
		t.Fatalf("MainSHA = %q %q %v", sha, subject, err)
	}
	for sha, want := range map[string]bool{mainSHA: true, sideSHA: false, "deadbeefdeadbeef": false, "--all": false} {
		got, err := OnMain(context.Background(), repo, sha)
		if err != nil || got != want {
			t.Errorf("OnMain(%q) = %v, %v; want %v", sha, got, err, want)
		}
	}
}

// gitRepoSide adds a commit on a side branch of an existing repo.
func gitRepoSide(t *testing.T, repo string) (string, string, string) {
	t.Helper()
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo, "-c", "user.name=t", "-c", "user.email=t@example.invalid", "-c", "commit.gpgsign=false"}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("checkout", "-q", "side")
	run("commit", "-q", "--allow-empty", "-m", "another side commit")
	side := trim(run("rev-parse", "HEAD"))
	run("checkout", "-q", "main")
	return repo, "", side
}
