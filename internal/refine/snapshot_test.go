package refine

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func commitFile(t *testing.T, repo, name, text string) string {
	t.Helper()
	writeFile(t, filepath.Join(repo, name), text)
	git(t, repo, "add", name)
	git(t, repo, "commit", "-q", "-m", "add "+name)
	return git(t, repo, "rev-parse", "HEAD")
}

// remoteSetup returns a clone whose origin has one commit more than the clone.
func remoteSetup(t *testing.T) (clone, latest string) {
	t.Helper()
	root := t.TempDir()
	origin := filepath.Join(root, "origin.git")
	git(t, root, "init", "-q", "--bare", "-b", "main", origin)
	seed := filepath.Join(root, "seed")
	git(t, root, "clone", "-q", origin, seed)
	git(t, seed, "checkout", "-q", "-B", "main")
	commitFile(t, seed, "old.txt", "old")
	git(t, seed, "push", "-q", "origin", "main")
	clone = filepath.Join(root, "clone")
	git(t, root, "clone", "-q", origin, clone)
	latest = commitFile(t, seed, "docs/new.md", "new")
	git(t, seed, "push", "-q", "origin", "main")
	return clone, latest
}

func TestSnapshotReadsLatestOrigin(t *testing.T) {
	clone, latest := remoteSetup(t)
	localHead := git(t, clone, "rev-parse", "HEAD")
	snap := (&snapshotter{}).Take(t.Context(), clone)
	defer snap.Close()
	if snap.SHA != latest || snap.Ref != "origin/main" || snap.Warning != "" {
		t.Fatalf("snapshot = %+v, want sha %s", snap, latest)
	}
	if snap.Dir == clone {
		t.Fatal("snapshot reads the main checkout")
	}
	if b, err := os.ReadFile(filepath.Join(snap.Dir, "docs/new.md")); err != nil || string(b) != "new" {
		t.Errorf("new file = %q, %v", b, err)
	}
	if _, err := os.Lstat(filepath.Join(snap.Dir, ".git")); err == nil {
		t.Error("snapshot has a .git")
	}
	if got := git(t, clone, "rev-parse", "HEAD"); got != localHead {
		t.Errorf("local HEAD moved to %s", got)
	}
	if _, err := os.Lstat(filepath.Join(clone, "docs/new.md")); err == nil {
		t.Error("the main checkout was updated")
	}
	snap.Close()
	if _, err := os.Lstat(snap.Dir); err == nil {
		t.Error("snapshot directory was not removed")
	}
}

func TestSnapshotFetchFailureFallsBackToHead(t *testing.T) {
	clone, _ := remoteSetup(t)
	git(t, clone, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	head := git(t, clone, "rev-parse", "HEAD")
	snap := (&snapshotter{}).Take(t.Context(), clone)
	defer snap.Close()
	if snap.SHA != head || snap.Ref != "HEAD" || !strings.Contains(snap.Warning, "Could not fetch origin") {
		t.Fatalf("snapshot = %+v", snap)
	}
	if _, err := os.Lstat(filepath.Join(snap.Dir, "old.txt")); err != nil {
		t.Errorf("HEAD content missing: %v", err)
	}
}

func TestSnapshotWithoutRemoteFallsBackToHead(t *testing.T) {
	repo := t.TempDir()
	git(t, repo, "init", "-q", "-b", "main")
	head := commitFile(t, repo, "a.txt", "a")
	snap := (&snapshotter{}).Take(t.Context(), repo)
	defer snap.Close()
	if snap.SHA != head || snap.Ref != "HEAD" || snap.Warning == "" {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestSnapshotNoOriginHead(t *testing.T) {
	clone, _ := remoteSetup(t)
	// Newer git recreates a missing origin/HEAD on fetch unless told not to.
	git(t, clone, "config", "remote.origin.followRemoteHEAD", "never")
	git(t, clone, "remote", "set-head", "origin", "-d")
	head := git(t, clone, "rev-parse", "HEAD")
	snap := (&snapshotter{}).Take(t.Context(), clone)
	defer snap.Close()
	if snap.SHA != head || snap.Ref != "HEAD" || !strings.Contains(snap.Warning, "default branch") {
		t.Fatalf("snapshot = %+v", snap)
	}
}

func TestSnapshotNotAGitRepositoryReadsTheDirectory(t *testing.T) {
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "a.txt"), "a")
	snap := (&snapshotter{}).Take(t.Context(), dir)
	defer snap.Close()
	if snap.Dir != dir || snap.SHA != "" || snap.Ref != "" || !strings.Contains(snap.Warning, "snapshot") {
		t.Fatalf("snapshot = %+v", snap)
	}
	snap.Close()
	if _, err := os.Stat(dir); err != nil {
		t.Errorf("Close removed the repository: %v", err)
	}
}

// fakeWorkspace is a workspace on another machine: its directories are not
// made by this package.
type fakeWorkspace struct {
	dir      string
	checkErr error
	calls    chan string
}

func (w *fakeWorkspace) CheckRepo(context.Context, string) error { return w.checkErr }

func (w *fakeWorkspace) take(what string) Snapshot {
	w.calls <- what
	return Snapshot{Dir: w.dir, Release: func() { w.calls <- "release" }}
}

func (w *fakeWorkspace) Snapshot(_ context.Context, repo string) Snapshot {
	return w.take("snapshot " + repo)
}

func (w *fakeWorkspace) Empty(context.Context) (Snapshot, error) { return w.take("empty"), nil }

func TestRunReadsTheConfiguredWorkspace(t *testing.T) {
	for _, withRepo := range []bool{true, false} {
		s := newStore(t)
		repo, want := t.TempDir(), "empty"
		in := model.CreateProjectInput{Prefix: "WSP", Name: "Workspace"}
		if withRepo {
			in.RepoPath, want = &repo, "snapshot "+repo
		}
		if _, err := s.CreateProject(t.Context(), "owner", in); err != nil {
			t.Fatal(err)
		}
		task, err := s.CreateTask(t.Context(), "owner", "WSP", model.CreateTaskInput{Title: "x"})
		if err != nil {
			t.Fatal(err)
		}
		id, err := model.ParseDisplayID(task.DisplayID)
		if err != nil {
			t.Fatal(err)
		}
		f := newFakeRunner()
		w := &fakeWorkspace{dir: t.TempDir(), calls: make(chan string, 4)}
		m := NewManager(s, f, Config{ClaudePath: "/usr/bin/claude", MaxConcurrent: 1, Workspace: w}, "")
		t.Cleanup(m.Close)
		if _, err := m.Start(t.Context(), "owner", id); err != nil {
			t.Fatal(err)
		}
		c := f.next(t)
		if got := <-w.calls; got != want || c.workDir != w.dir {
			t.Errorf("workspace call = %q in %s, want %q in %s", got, c.workDir, want, w.dir)
		}
		c.reply <- result{out: Output{Title: "t", Body: "b"}}
		waitState(t, s, id, model.RefinementSucceeded)
		waitFor(t, "release", func() bool { return len(w.calls) == 1 })

		if withRepo {
			w.checkErr = errors.New("not here")
			if _, err := m.Start(t.Context(), "owner", id); !errors.Is(err, store.ErrInvalid) {
				t.Errorf("Start with a missing repository = %v, want ErrInvalid", err)
			}
		}
	}
}
