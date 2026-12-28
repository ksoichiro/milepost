package refine

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/ksoichiro/milepost/internal/runner"
)

// fetchTimeout keeps an unreachable remote from holding up a run.
const fetchTimeout = 30 * time.Second

// Snapshot is the tree a refine run reads. Ref and SHA name the commit it was
// taken from and are empty when the directory is the repository as it is.
type Snapshot struct {
	Dir     string
	Ref     string
	SHA     string
	Warning string
	// Release frees what was made for the run. Nil when there is nothing to
	// free, as for the repository itself.
	Release func()
}

// Close removes a directory made for the run. It never removes the repository.
func (s Snapshot) Close() {
	if s.Release != nil {
		s.Release()
	}
}

// Checked says which commit was read, for the end of an objection.
func (s Snapshot) Checked() string {
	if s.SHA == "" {
		return ""
	}
	return "Checked against " + s.Ref + " at " + s.SHA[:min(len(s.SHA), 7)] + "."
}

func removeDir(dir string) func() { return func() { _ = os.RemoveAll(dir) } }

// Workspace prepares the directory a refine run reads, on the machine that
// runs the backend's CLI.
type Workspace interface {
	// CheckRepo returns nil when path is a directory, else why it is not.
	CheckRepo(ctx context.Context, path string) error
	// Snapshot takes the tree of the repository a run reads. It never fails:
	// a problem ends in reading something else, with a Warning.
	Snapshot(ctx context.Context, repo string) Snapshot
	// Empty makes an empty directory for a run without a repository.
	Empty(ctx context.Context) (Snapshot, error)
}

// localWorkspace is the Local Runner's Workspace: the server's own machine.
type localWorkspace struct {
	runner.Local
	snapshots snapshotter
}

var _ Workspace = (*localWorkspace)(nil)

func (w *localWorkspace) CheckRepo(ctx context.Context, path string) error {
	return w.CheckDir(ctx, path)
}

func (w *localWorkspace) Snapshot(ctx context.Context, repo string) Snapshot {
	return w.snapshots.Take(ctx, repo)
}

func (w *localWorkspace) Empty(context.Context) (Snapshot, error) {
	dir, err := os.MkdirTemp("", "milepost-refine-")
	if err != nil {
		return Snapshot{}, err
	}
	return Snapshot{Dir: dir, Release: removeDir(dir)}, nil
}

// snapshotter extracts the remote default branch into a temporary directory so
// the main checkout, which may be behind or on another branch, is not read
// (refine origin design 2.1).
type snapshotter struct {
	mu    sync.Mutex
	repos map[string]*sync.Mutex
}

// repoLock serializes fetches of one repository.
func (sn *snapshotter) repoLock(repo string) *sync.Mutex {
	sn.mu.Lock()
	defer sn.mu.Unlock()
	if sn.repos == nil {
		sn.repos = map[string]*sync.Mutex{}
	}
	if sn.repos[repo] == nil {
		sn.repos[repo] = &sync.Mutex{}
	}
	return sn.repos[repo]
}

// Take never fails: each problem reads something else and sets Warning
// (design 2.2).
func (sn *snapshotter) Take(ctx context.Context, repo string) Snapshot {
	inPlace := func(why string) Snapshot {
		return Snapshot{Dir: repo, Warning: "Could not take a snapshot of the repository (" + why + "), so its working tree was read as it is."}
	}
	if _, err := gitOut(ctx, repo, "rev-parse", "--git-dir"); err != nil {
		return inPlace("not a git repository")
	}

	ref, warning := sn.resolve(ctx, repo)
	sha, err := gitOut(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
	if err != nil {
		return inPlace("no commits")
	}
	dir, err := os.MkdirTemp("", "milepost-refine-")
	if err != nil {
		return inPlace(err.Error())
	}
	if err := extract(ctx, repo, sha, dir); err != nil {
		_ = os.RemoveAll(dir)
		return inPlace(err.Error())
	}
	return Snapshot{Dir: dir, Ref: ref, SHA: sha, Warning: warning, Release: removeDir(dir)}
}

// resolve fetches origin and returns the ref to read: the remote default
// branch, or HEAD with a warning.
func (sn *snapshotter) resolve(ctx context.Context, repo string) (ref, warning string) {
	l := sn.repoLock(repo)
	l.Lock()
	defer l.Unlock()
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	_, err := gitOut(fctx, repo, "fetch", "origin")
	cancel()
	if err != nil {
		return "HEAD", "Could not fetch origin, so the local HEAD was read instead of the latest remote default branch."
	}
	ref, err = gitOut(ctx, repo, "symbolic-ref", "--short", "refs/remotes/origin/HEAD")
	if err != nil {
		return "HEAD", "Origin has no default branch (origin/HEAD), so the local HEAD was read."
	}
	return ref, ""
}

// extract unpacks a commit's tree into dir without a .git and without
// touching the repository.
func extract(ctx context.Context, repo, sha, dir string) error {
	arch := exec.CommandContext(ctx, "git", "archive", "--format=tar", sha)
	arch.Dir = repo
	untar := exec.CommandContext(ctx, "tar", "-x", "-f", "-", "-C", dir)
	// Separate buffers: exec copies each command's stderr in its own goroutine.
	var archErr, untarErr bytes.Buffer
	arch.Stderr, untar.Stderr = &archErr, &untarErr
	pipe, err := arch.StdoutPipe()
	if err != nil {
		return err
	}
	untar.Stdin = pipe
	if err := untar.Start(); err != nil {
		return err
	}
	if err := arch.Run(); err != nil {
		_ = untar.Process.Kill()
		_ = untar.Wait()
		return fmt.Errorf("git archive: %w: %s", err, strings.TrimSpace(archErr.String()))
	}
	if err := untar.Wait(); err != nil {
		return fmt.Errorf("tar: %w: %s", err, strings.TrimSpace(untarErr.String()))
	}
	return nil
}

func gitOut(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return strings.TrimSpace(stdout.String()), nil
}
