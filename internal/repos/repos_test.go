package repos

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/ksoichiro/milepost/internal/gitenv/gitenvtest"
	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
	"github.com/ksoichiro/milepost/internal/store/storetest"
)

// isolateGit keeps the owner's git config (signing, hooks) out of the test
// and gives commits an identity.
func isolateGit(t *testing.T) {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_AUTHOR_NAME", "t")
	t.Setenv("GIT_AUTHOR_EMAIL", "t@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "t")
	t.Setenv("GIT_COMMITTER_EMAIL", "t@example.com")
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := storetest.Open(t.Context(), filepath.Join(t.TempDir(), "fuda.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return st
}

func project(t *testing.T, st *store.Store, prefix, desc string) *model.Project {
	t.Helper()
	p, err := st.CreateProject(t.Context(), "tester", model.CreateProjectInput{Prefix: prefix, Name: prefix + " notes", Description: desc})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// localRemote is a repository with one commit that a test Manager may clone
// over the file transport, which the production Manager refuses.
func localRemote(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	git(t, dir, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("a\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "add", "a.txt")
	git(t, dir, "commit", "-q", "-m", "a")
	return dir
}

// testManager allows file:// clones of local repositories.
func testManager(t *testing.T) *Manager {
	t.Helper()
	m := New(filepath.Join(t.TempDir(), "repos"))
	m.allowProtocol = "file"
	m.checkURL = func(string) error { return nil }
	return m
}

func TestCheckURL(t *testing.T) {
	for _, u := range []string{
		"https://github.com/o/r.git",
		"ssh://git@github.com/o/r.git",
		"ssh://git@example.com:2222/o/r",
		"git@github.com:o/r.git",
		"me@host.example:/srv/git/r",
	} {
		if err := CheckURL(u); err != nil {
			t.Errorf("CheckURL(%q) = %v, want nil", u, err)
		}
	}
	for _, u := range []string{
		"",
		"http://github.com/o/r.git",
		"file:///tmp/r",
		"ext::sh -c touch% /tmp/x",
		"-uhttps://x",
		"--upload-pack=touch /tmp/x",
		"https://",
		"github.com:o/r.git",
		"git@github.com::o/r",
		"/tmp/r",
		"git@host:o/r with space",
		"https://example.com/r\n",
	} {
		if err := CheckURL(u); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("CheckURL(%q) = %v, want ErrInvalid", u, err)
		}
	}
}

func TestCreateInit(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "REC", "Things I keep")
	m := New(filepath.Join(t.TempDir(), "repos"))
	p, err := m.Create(t.Context(), st, "tester", "REC", "")
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(m.Root(), "rec")
	if p.RepoPath == nil || *p.RepoPath != want || !p.RepoManaged || p.Integration != model.IntegrationLocalMerge {
		t.Fatalf("project = %+v", p)
	}
	if b := git(t, want, "branch", "--show-current"); b != "main" {
		t.Errorf("branch = %q, want main", b)
	}
	readme, err := os.ReadFile(filepath.Join(want, "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(readme), "# REC notes") || !strings.Contains(string(readme), "Things I keep") {
		t.Errorf("README = %q", readme)
	}
	if s := git(t, want, "status", "--porcelain"); s != "" {
		t.Errorf("README not committed: %q", s)
	}
	// The project has a repository now.
	if _, err := m.Create(t.Context(), st, "tester", "REC", ""); !errors.Is(err, store.ErrConflict) {
		t.Errorf("second Create err = %v, want ErrConflict", err)
	}
}

// The server sets the login shell environment as the base of git commands,
// so a commit is signed with a gpg that only the login PATH finds (launchd's
// PATH lacks Homebrew).
func TestCreateInitSignsWithLoginPath(t *testing.T) {
	isolateGit(t)
	t.Setenv("GIT_CONFIG_GLOBAL", gitenvtest.WriteGlobalConfig(t))
	st := newStore(t)
	project(t, st, "SIG", "")
	m := New(filepath.Join(t.TempDir(), "repos"))

	// Without it, the signing program is not found and nothing is left.
	if _, err := m.Create(t.Context(), st, "tester", "SIG", ""); err == nil || !strings.Contains(err.Error(), gitenvtest.GPGProgram) {
		t.Fatalf("Create without the login PATH err = %v, want the missing %s", err, gitenvtest.GPGProgram)
	}
	dir := filepath.Join(m.Root(), "sig")
	if _, err := os.Lstat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed Create left %s: %v", dir, err)
	}

	gitenvtest.UseLoginPath(t)
	if _, err := m.Create(t.Context(), st, "tester", "SIG", ""); err != nil {
		t.Fatal(err)
	}
	if c := git(t, dir, "cat-file", "commit", "HEAD"); !strings.Contains(c, "gpgsig ") {
		t.Errorf("initial commit is not signed:\n%s", c)
	}
}

func TestCreateClone(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "CLN", "")
	remote := localRemote(t)
	m := testManager(t)
	url := "file://" + remote
	p, err := m.Create(t.Context(), st, "tester", "CLN", url)
	if err != nil {
		t.Fatal(err)
	}
	if !p.RepoManaged || p.RepoCloneURL != url || p.Integration != model.IntegrationPR {
		t.Fatalf("project = %+v", p)
	}
	if _, err := os.Stat(filepath.Join(*p.RepoPath, "a.txt")); err != nil {
		t.Errorf("clone has no a.txt: %v", err)
	}
}

func TestCreateRefusesBadURLAndExistingDir(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "BAD", "")
	m := New(filepath.Join(t.TempDir(), "repos"))
	if _, err := m.Create(t.Context(), st, "tester", "BAD", "file:///tmp/x"); !errors.Is(err, store.ErrInvalid) {
		t.Errorf("file URL err = %v, want ErrInvalid", err)
	}
	// A leftover directory is not adopted.
	left := filepath.Join(m.Root(), "bad")
	if err := os.MkdirAll(left, 0o755); err != nil {
		t.Fatal(err)
	}
	_, err := m.Create(t.Context(), st, "tester", "BAD", "")
	if !errors.Is(err, store.ErrInvalid) || !strings.Contains(err.Error(), left) {
		t.Errorf("existing dir err = %v, want ErrInvalid naming %s", err, left)
	}
	p, err := st.GetProject(t.Context(), "BAD")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath != nil {
		t.Errorf("project changed: %+v", p)
	}
}

func TestCreateCloneFailureLeavesNothing(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "MIS", "")
	m := testManager(t)
	_, err := m.Create(t.Context(), st, "tester", "MIS", "file://"+filepath.Join(t.TempDir(), "missing"))
	if !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	if _, err := os.Stat(filepath.Join(m.Root(), "mis")); !os.IsNotExist(err) {
		t.Errorf("directory left behind: %v", err)
	}
	p, err := st.GetProject(t.Context(), "MIS")
	if err != nil {
		t.Fatal(err)
	}
	if p.RepoPath != nil {
		t.Errorf("project changed: %+v", p)
	}
}

func TestCreateConcurrentRequestsOneWins(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "RACE", "")
	m := New(filepath.Join(t.TempDir(), "repos"))
	var wg sync.WaitGroup
	errs := make([]error, 4)
	for i := range errs {
		wg.Go(func() {
			_, errs[i] = m.Create(context.Background(), st, "tester", "RACE", "")
		})
	}
	wg.Wait()
	ok := 0
	for _, err := range errs {
		switch {
		case err == nil:
			ok++
		case errors.Is(err, store.ErrConflict), errors.Is(err, store.ErrInvalid):
		default:
			t.Errorf("unexpected err %v", err)
		}
	}
	if ok != 1 {
		t.Errorf("%d creations succeeded, want 1 (errs %v)", ok, errs)
	}
}

func TestEnsureCheckout(t *testing.T) {
	isolateGit(t)
	st := newStore(t)
	project(t, st, "ENS", "")
	remote := localRemote(t)
	m := testManager(t)
	p, err := m.Create(t.Context(), st, "tester", "ENS", "file://"+remote)
	if err != nil {
		t.Fatal(err)
	}
	// Present: nothing to do.
	if err := m.EnsureCheckout(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	// Missing (a new machine, a deleted folder): cloned again.
	if err := os.RemoveAll(*p.RepoPath); err != nil {
		t.Fatal(err)
	}
	if err := m.EnsureCheckout(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(*p.RepoPath, "a.txt")); err != nil {
		t.Errorf("not cloned again: %v", err)
	}
	// Without a clone URL a missing directory stays missing; the caller
	// reports it as before.
	gone := filepath.Join(t.TempDir(), "gone")
	if err := m.EnsureCheckout(t.Context(), &model.Project{ID: "x", RepoPath: &gone}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(gone); !os.IsNotExist(err) {
		t.Errorf("created %s without a URL", gone)
	}
}

func TestMake(t *testing.T) {
	isolateGit(t)
	m := testManager(t)
	ctx := t.Context()
	remote := localRemote(t)

	// An earlier try was cut off.
	left := filepath.Join(m.root, ".new-run")
	if err := os.MkdirAll(filepath.Join(left, "x"), 0o755); err != nil {
		t.Fatal(err)
	}
	in := NewRepo{Prefix: "RUN", Name: "Runners", Description: "About it", Owner: "job-1"}
	dir, err := m.Make(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(m.root, "run") {
		t.Fatalf("dir = %s", dir)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "README.md")); string(b) != "# Runners\n\nAbout it\n" {
		t.Fatalf("README = %q", b)
	}
	if _, err := os.Stat(left); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the half-made repository is still there: %v", err)
	}
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "work since then")
	head := git(t, dir, "rev-parse", "HEAD")
	if again, err := m.Make(ctx, in); err != nil || again != dir || git(t, dir, "rev-parse", "HEAD") != head {
		t.Fatalf("the same work again: %s, %v", again, err)
	}
	in.Owner = "job-2"
	if _, err := m.Make(ctx, in); !errors.Is(err, store.ErrInvalid) {
		t.Fatalf("other work: %v", err)
	}

	clone, err := m.Make(ctx, NewRepo{Prefix: "CLN", CloneURL: "file://" + remote, Owner: "job-3"})
	if err != nil {
		t.Fatal(err)
	}
	if git(t, clone, "rev-parse", "HEAD") != git(t, remote, "rev-parse", "HEAD") {
		t.Fatal("the clone is not the remote")
	}
	if _, err := m.Make(ctx, NewRepo{Prefix: "BAD", CloneURL: "file:///none", Owner: "job-4"}); err == nil {
		t.Fatal("cloned nothing")
	}
	entries, err := os.ReadDir(m.root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestMakeRefuses(t *testing.T) {
	m := New(filepath.Join(t.TempDir(), "repos"))
	for _, in := range []NewRepo{
		{Prefix: "", Owner: "j"}, {Prefix: "..", Owner: "j"}, {Prefix: ".git", Owner: "j"}, {Prefix: "a/b", Owner: "j"}, {Prefix: "../a", Owner: "j"},
		{Prefix: "RUN"}, {Prefix: "RUN", Owner: "j", CloneURL: "file:///etc"},
	} {
		if dir, err := m.Make(t.Context(), in); !errors.Is(err, store.ErrInvalid) {
			t.Errorf("%+v: %q, %v", in, dir, err)
		}
	}
	if _, err := os.Stat(m.root); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("something was made: %v", err)
	}
}
