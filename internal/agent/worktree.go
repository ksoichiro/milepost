package agent

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/gitenv"
)

// maxNameTries bounds the search for a free worktree directory and branch
// name. The branch name space holds 2500 names, so running out means
// something else is wrong.
const maxNameTries = 50

// fetchTimeout keeps an unreachable remote from holding up a start.
const fetchTimeout = 30 * time.Second

// ErrWorktreeDirty is returned by Remove when the worktree has uncommitted or
// untracked changes. The worktree and its branch are left alone.
var ErrWorktreeDirty = errors.New("worktree has uncommitted changes")

// pickName is a variable so tests can force branch name collisions.
var pickName = randomName

// Worktree is a git worktree made for a session.
type Worktree struct {
	Path, Branch, BaseCommit string
}

// Change is one file that differs from a session's base (design 4.13).
type Change struct {
	Path   string `json:"path"`
	Status string `json:"status" doc:"A, M, D, R or ? (untracked)"`
}

// Worktrees creates and removes the worktrees of agent sessions under Root.
type Worktrees struct {
	Root string
	// Git runs git in dir and returns its stdout. Nil runs the git on PATH.
	Git func(ctx context.Context, dir string, args ...string) (string, error)
	// Owner names the work that CreateFrom makes a worktree for. It is written
	// next to the branch, so that RemoveOwned finds a worktree whose maker was
	// cut off before it could tell anyone. Empty writes nothing.
	Owner string
	// OriginBase lets a new worktree start from origin's copy of a base branch
	// that is not in the repository.
	OriginBase bool
}

func (w Worktrees) git(ctx context.Context, dir string, args ...string) (string, error) {
	if w.Git != nil {
		return w.Git(ctx, dir, args...)
	}
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	// A credential prompt would hang the server; fail instead.
	cmd.Env = append(gitenv.Environ(), "GIT_TERMINAL_PROMPT=0")
	// A grandchild (git-remote-https, ssh, a hook) can hold the output pipes
	// after git itself was killed at the context deadline. Stop waiting for
	// them shortly after, as ghCLI.run does.
	cmd.WaitDelay = 2 * time.Second
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

// Fetch updates origin in repo. A failure is ignored, as in base: the
// repository may have no remote or be offline.
func (w Worktrees) Fetch(ctx context.Context, repo string) {
	fctx, cancel := context.WithTimeout(ctx, fetchTimeout)
	defer cancel()
	_, _ = w.git(fctx, repo, "fetch", "origin")
}

// base fetches origin (a failure is ignored: the repository may have no
// remote or be offline) and returns the commit new branches start from:
// origin/HEAD when it resolves, else HEAD.
func (w Worktrees) base(ctx context.Context, repo string) (string, error) {
	w.Fetch(ctx, repo)
	for _, ref := range []string{"origin/HEAD", "HEAD"} {
		out, err := w.git(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
		if err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", errors.New("the repository has no commits")
}

// EnsureInitialCommit makes a first commit in repo when it has none, so a
// worktree has a commit to start from. It reports whether it made one. The
// commit holds a README.md with the project name and description, as the
// repository milepost creates itself does. An existing README.md is left alone
// and other files stay untracked: the commit is empty then, so nothing the
// owner has not staged is committed for them. The owner's git config applies
// (identity, signing).
func (w Worktrees) EnsureInitialCommit(ctx context.Context, repo, name, description string) (bool, error) {
	if _, err := w.base(ctx, repo); err == nil {
		return false, nil
	}
	readme := filepath.Join(repo, "README.md")
	if !exists(readme) {
		body := "# " + name + "\n"
		if d := strings.TrimSpace(description); d != "" {
			body += "\n" + d + "\n"
		}
		if err := os.WriteFile(readme, []byte(body), 0o644); err != nil {
			return false, fmt.Errorf("write README.md: %w", err)
		}
		if _, err := w.git(ctx, repo, "add", "--", "README.md"); err != nil {
			return false, err
		}
	}
	// --allow-empty covers the existing README.md case, where nothing is staged.
	if _, err := w.git(ctx, repo, "commit", "--quiet", "--allow-empty", "-m", "Initial commit"); err != nil {
		return false, err
	}
	return true, nil
}

func (w Worktrees) branchExists(ctx context.Context, repo, branch string) bool {
	_, err := w.git(ctx, repo, "rev-parse", "--verify", "-q", "refs/heads/"+branch)
	return err == nil
}

func isDir(path string) bool {
	fi, err := os.Stat(path)
	return err == nil && fi.IsDir()
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Base is a branch of another task that a new worktree starts from instead of
// origin/HEAD. SHA is the tip recorded for it, used when the branch is gone.
type Base struct {
	Branch, SHA string
}

// fromBase returns the commit of b: the branch tip when the branch exists in
// repo, else origin's copy of it with OriginBase, else the recorded SHA when
// that commit exists. It fetches only for origin's copy, because the branch
// normally lives in the repository the worktrees are made from.
func (w Worktrees) fromBase(ctx context.Context, repo string, b Base) (string, error) {
	refs := []string{"refs/heads/" + b.Branch}
	if w.OriginBase && !w.branchExists(ctx, repo, b.Branch) {
		w.Fetch(ctx, repo)
		refs = append(refs, "refs/remotes/origin/"+b.Branch)
	}
	if b.SHA != "" {
		refs = append(refs, b.SHA)
	}
	for _, ref := range refs {
		out, err := w.git(ctx, repo, "rev-parse", "--verify", "-q", ref+"^{commit}")
		if err == nil {
			return strings.TrimSpace(out), nil
		}
	}
	return "", &wireError{msg: fmt.Sprintf("base branch %s not found in the repository", b.Branch), kind: ErrBaseMissing}
}

// Create makes a worktree at <Root>/<lower prefix>/<lower task> on a new
// branch with a generated name (design 4.5). task is the display ID of the
// task, such as MOD-7. When that directory is taken, <lower task>-2, -3 and
// so on are tried. The branch carries no task ID: it reaches the remote.
func (w Worktrees) Create(ctx context.Context, repo, task string) (Worktree, error) {
	return w.CreateFrom(ctx, repo, task, Base{})
}

// CreateFrom is Create with the new branch starting at from. A zero from
// means origin/HEAD, as in Create.
func (w Worktrees) CreateFrom(ctx context.Context, repo, task string, from Base) (Worktree, error) {
	// Forget a registration whose directory was removed by hand, or git
	// refuses to add a worktree at the same path.
	_, _ = w.git(ctx, repo, "worktree", "prune")
	stem := strings.ToLower(task)
	i := strings.LastIndex(stem, "-")
	if i <= 0 {
		return Worktree{}, fmt.Errorf("invalid task ID %q", task)
	}
	var base string
	var err error
	if from.Branch != "" {
		base, err = w.fromBase(ctx, repo, from)
	} else {
		base, err = w.base(ctx, repo)
	}
	if err != nil {
		return Worktree{}, err
	}
	dir := filepath.Join(w.Root, stem[:i])
	// The directory and the branch are searched separately: the directory
	// steps through suffixes of the task ID, the branch through random names.
	n, branch := 1, ""
	for range maxNameTries {
		name := stem
		if n > 1 {
			name += "-" + strconv.Itoa(n)
		}
		path := filepath.Join(dir, name)
		if exists(path) {
			n++
			continue
		}
		if branch == "" || w.branchExists(ctx, repo, branch) {
			branch = pickName()
			if w.branchExists(ctx, repo, branch) {
				continue
			}
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return Worktree{}, fmt.Errorf("create worktree root: %w", err)
		}
		if err := w.own(ctx, repo, branch); err != nil {
			return Worktree{}, err
		}
		if _, err := w.git(ctx, repo, "worktree", "add", "--no-track", "-b", branch, "--", path, base); err != nil {
			w.disown(ctx, repo, branch)
			// Another session took the path or the branch since the checks
			// above. Judge by the state rather than git's message, so a real
			// failure (no base commit, permissions) is still returned at once.
			if exists(path) || w.branchExists(ctx, repo, branch) {
				continue
			}
			return Worktree{}, err
		}
		return Worktree{Path: path, Branch: branch, BaseCommit: base}, nil
	}
	return Worktree{}, errors.New("no free worktree name found")
}

const ownerKey = "milepost-job"

// own marks branch as made for Owner. It comes before the branch exists, so
// there is no moment at which a worktree has no mark.
func (w Worktrees) own(ctx context.Context, repo, branch string) error {
	if w.Owner == "" {
		return nil
	}
	_, err := w.git(ctx, repo, "config", "branch."+branch+"."+ownerKey, w.Owner)
	return err
}

func (w Worktrees) disown(ctx context.Context, repo, branch string) {
	if w.Owner != "" {
		_, _ = w.git(context.WithoutCancel(ctx), repo, "config", "--unset", "branch."+branch+"."+ownerKey)
	}
}

// RemoveOwned removes the worktrees and branches that an earlier try of the
// same Owner made. Nothing can have worked in them: their maker never
// reported them.
func (w Worktrees) RemoveOwned(ctx context.Context, repo string) error {
	if w.Owner == "" {
		return nil
	}
	// It fails when no branch has the key.
	out, _ := w.git(ctx, repo, "config", "--get-regexp", `^branch\..*\.`+ownerKey+"$")
	var linked []Worktree
	for line := range strings.Lines(out) {
		key, owner, _ := strings.Cut(strings.TrimRight(line, "\n"), " ")
		if owner != w.Owner {
			continue
		}
		branch := strings.TrimSuffix(strings.TrimPrefix(key, "branch."), "."+ownerKey)
		if linked == nil {
			var err error
			if linked, err = w.ListLinked(ctx, repo); err != nil {
				return err
			}
		}
		for _, wt := range linked {
			if wt.Branch == branch {
				if _, err := w.git(ctx, repo, "worktree", "remove", "--force", "--force", "--", wt.Path); err != nil {
					return err
				}
			}
		}
		// A worktree without its directory still holds the branch.
		if _, err := w.git(ctx, repo, "worktree", "prune"); err != nil {
			return err
		}
		if w.branchExists(ctx, repo, branch) {
			if _, err := w.git(ctx, repo, "branch", "-D", "--", branch); err != nil {
				return err
			}
		}
		w.disown(ctx, repo, branch)
	}
	return nil
}

// canonical resolves symlinks (on macOS /tmp is /private/tmp), so paths that
// git and the store write differently still compare equal.
func canonical(path string) string {
	if p, err := filepath.EvalSymlinks(path); err == nil {
		return p
	}
	return filepath.Clean(path)
}

// SessionPath returns path as sessions record it. Create joins it to Root as
// configured, while git reports it with the symlinks resolved. A path outside
// Root is returned unchanged.
func (w Worktrees) SessionPath(path string) string {
	if w.Root == "" {
		return path
	}
	rel, err := filepath.Rel(canonical(w.Root), canonical(path))
	if err != nil || !filepath.IsLocal(rel) {
		return path
	}
	return filepath.Join(w.Root, rel)
}

var suffixRE = regexp.MustCompile(`-\d+$`)

// Recreate makes the worktree at path again on a new branch, <branch>-2,
// then -3 and so on, from a fresh base (design 4.5). A directory at path
// without a .git entry is no worktree: hooks of the agent that ran there can
// write into the path right after git removed it. It is moved aside and its
// entries go into the new worktree; the warnings name what had to stay
// behind. When path cannot be made, the worktree goes to the same name under
// Root, so the returned path can differ from path.
func (w Worktrees) Recreate(ctx context.Context, repo, path, branch string) (Worktree, []string, error) {
	var stray string
	if exists(path) {
		if exists(filepath.Join(path, ".git")) {
			return Worktree{}, nil, fmt.Errorf("worktree path %s already exists", path)
		}
		stray = fmt.Sprintf("%s.stale-%d", path, time.Now().Unix())
		if err := os.Rename(path, stray); err != nil {
			return Worktree{}, nil, fmt.Errorf("move aside %s: %w", path, err)
		}
	}
	wt, err := w.recreate(ctx, repo, path, branch)
	if err != nil {
		if stray != "" {
			_ = os.Rename(stray, path)
		}
		return Worktree{}, nil, err
	}
	if stray == "" {
		return wt, nil, nil
	}
	if kept := moveInto(stray, wt.Path); len(kept) > 0 {
		return wt, []string{fmt.Sprintf("Files left at the old worktree path clash with the recreated worktree and were kept in %s: %s",
			stray, strings.Join(kept, ", "))}, nil
	}
	_ = os.RemoveAll(stray)
	return wt, nil, nil
}

// Restore makes the worktree at path again for a session that is not
// finished, whose directory was removed by hand. It checks out branch again
// when the branch still exists, so the committed work is there, and keeps
// baseCommit. Otherwise (the branch is gone, or checked out elsewhere) it
// falls back to Recreate.
func (w Worktrees) Restore(ctx context.Context, repo, path, branch, baseCommit string) (Worktree, []string, error) {
	if !exists(path) && branch != "" && baseCommit != "" {
		// Forget a registration whose directory is gone, or git refuses the path.
		_, _ = w.git(ctx, repo, "worktree", "prune")
		if w.branchExists(ctx, repo, branch) {
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
				if _, err := w.git(ctx, repo, "worktree", "add", "--", path, branch); err == nil {
					return Worktree{Path: path, Branch: branch, BaseCommit: baseCommit}, nil, nil
				}
			}
		}
	}
	return w.Recreate(ctx, repo, path, branch)
}

func (w Worktrees) recreate(ctx context.Context, repo, path, branch string) (Worktree, error) {
	// Forget a registration whose directory is gone, or git refuses the path.
	_, _ = w.git(ctx, repo, "worktree", "prune")
	base, err := w.base(ctx, repo)
	if err != nil {
		return Worktree{}, err
	}
	wt, err := w.addSuffixed(ctx, repo, path, branch, base)
	if err == nil || w.Root == "" {
		return wt, err
	}
	// The path's last two elements are <lower prefix>/<name> (Create).
	fallback := filepath.Join(w.Root, filepath.Base(filepath.Dir(path)), filepath.Base(path))
	if fallback == path || exists(fallback) {
		return Worktree{}, err
	}
	wt, ferr := w.addSuffixed(ctx, repo, fallback, branch, base)
	if ferr != nil {
		return Worktree{}, fmt.Errorf("%w; under the worktree root: %v", err, ferr)
	}
	return wt, nil
}

func (w Worktrees) addSuffixed(ctx context.Context, repo, path, branch, base string) (Worktree, error) {
	stem := suffixRE.ReplaceAllString(branch, "")
	for n := 2; n < 2+maxNameTries; n++ {
		name := stem + "-" + strconv.Itoa(n)
		if w.branchExists(ctx, repo, name) {
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return Worktree{}, fmt.Errorf("create worktree root: %w", err)
		}
		if _, err := w.git(ctx, repo, "worktree", "add", "--no-track", "-b", name, "--", path, base); err != nil {
			// Taken since the check above: try the next suffix.
			if w.branchExists(ctx, repo, name) {
				continue
			}
			return Worktree{}, err
		}
		return Worktree{Path: path, Branch: name, BaseCommit: base}, nil
	}
	return Worktree{}, errors.New("no free branch name found")
}

// moveInto moves the entries of src into dst, merging directories, and
// returns the paths (relative to src) left in src because dst has them.
func moveInto(src, dst string) []string {
	var kept []string
	var walk func(rel string)
	walk = func(rel string) {
		entries, err := os.ReadDir(filepath.Join(src, rel))
		if err != nil {
			kept = append(kept, rel)
			return
		}
		for _, e := range entries {
			r := filepath.Join(rel, e.Name())
			to := filepath.Join(dst, r)
			fi, err := os.Lstat(to)
			switch {
			case os.IsNotExist(err):
				if err := os.Rename(filepath.Join(src, r), to); err != nil {
					kept = append(kept, r)
				}
			case err == nil && fi.IsDir() && e.IsDir():
				walk(r)
			default:
				kept = append(kept, r)
			}
		}
	}
	walk("")
	return kept
}

// Remove deletes a clean worktree. A worktree with uncommitted or
// untracked changes stays, with its branch, and gives ErrWorktreeDirty. With
// deleteBranch the local branch is deleted too (git branch -D).
func (w Worktrees) Remove(ctx context.Context, repo, path, branch string, deleteBranch bool) error {
	return w.remove(ctx, repo, path, branch, deleteBranch, "")
}

// RemovePRMerged is Remove for a branch whose pull request was merged. The
// branch is deleted only while its tip is contained in head, the pull
// request's head commit: unpushed commits are kept with the branch, and the
// worktree still goes. An empty or unknown head keeps the branch.
func (w Worktrees) RemovePRMerged(ctx context.Context, repo, path, branch, head string) error {
	if head == "" {
		head = "HEAD^{nonexistent}"
	}
	return w.remove(ctx, repo, path, branch, true, head)
}

// RemoveMerged is Remove for a branch that was merged locally into into. The
// branch is deleted only while its current tip is contained in into: commits
// made after the merge are kept with the branch, and the worktree still goes.
func (w Worktrees) RemoveMerged(ctx context.Context, repo, path, branch, into string) error {
	return w.remove(ctx, repo, path, branch, true, "refs/heads/"+into)
}

// into, when set, is the revision the branch tip must be contained in before
// the branch is deleted.
func (w Worktrees) remove(ctx context.Context, repo, path, branch string, deleteBranch bool, into string) error {
	if exists(path) {
		// none: diff.ignoreSubmodules or submodule.<name>.ignore must not hide a
		// dirty submodule from this check.
		out, err := w.git(ctx, path, "status", "--porcelain", "--ignore-submodules=none")
		if err != nil {
			return err
		}
		if strings.TrimSpace(out) != "" {
			return ErrWorktreeDirty
		}
		lost, err := w.submoduleOnlyWork(ctx, path)
		if err != nil {
			return err
		}
		if lost {
			return ErrWorktreeDirty
		}
		// --force: git refuses to remove a worktree with an initialized
		// submodule even when clean. The checks above already cover what plain
		// git would have refused for (tracked changes, untracked files).
		// Locked worktrees still fail: --force given once does not override a lock.
		if _, err := w.git(ctx, repo, "worktree", "remove", "--force", "--", path); err != nil {
			return err
		}
	} else if _, err := w.git(ctx, repo, "worktree", "prune"); err != nil {
		return err
	}
	if deleteBranch && w.branchExists(ctx, repo, branch) {
		if into != "" {
			if _, err := w.git(ctx, repo, "merge-base", "--is-ancestor", "refs/heads/"+branch, into); err != nil {
				slog.Warn("keep branch with commits not in "+into, "branch", branch)
				return nil
			}
		}
		if _, err := w.git(ctx, repo, "branch", "-D", "--", branch); err != nil {
			return err
		}
	}
	return nil
}

// submoduleOnlyWork reports whether an initialized submodule holds work that
// status does not show and that deleting the worktree would lose: a git
// directory under the worktree's admin directory goes with it. Stashes and
// commits on local branches that no remote has are such work.
func (w Worktrees) submoduleOnlyWork(ctx context.Context, path string) (bool, error) {
	if !exists(filepath.Join(path, ".gitmodules")) {
		return false, nil
	}
	out, err := w.git(ctx, path, "submodule", "foreach", "--quiet", "--recursive",
		"git stash list; git log -n 1 --branches --not --remotes --format=%H")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}

// RemoveForce deletes the worktree even with uncommitted changes, and its
// branch. Only for a session that never started, which holds no owner work.
func (w Worktrees) RemoveForce(ctx context.Context, repo, path, branch string) error {
	if exists(path) {
		if _, err := w.git(ctx, repo, "worktree", "remove", "--force", "--", path); err != nil {
			return err
		}
	} else if _, err := w.git(ctx, repo, "worktree", "prune"); err != nil {
		return err
	}
	if w.branchExists(ctx, repo, branch) {
		if _, err := w.git(ctx, repo, "branch", "-D", "--", branch); err != nil {
			return err
		}
	}
	return nil
}

// Changes lists the files that differ from base: committed and uncommitted
// changes of tracked files, plus untracked files (design 4.13).
func (w Worktrees) Changes(ctx context.Context, path, base string) ([]Change, error) {
	out, err := w.git(ctx, path, "diff", "--name-status", "--no-renames", "-z", "--end-of-options", base, "--")
	if err != nil {
		return nil, err
	}
	changes := []Change{}
	f := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; out != "" && i+1 < len(f); i += 2 {
		changes = append(changes, Change{Path: f[i+1], Status: f[i][:1]})
	}
	out, err = w.git(ctx, path, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	for _, p := range strings.Split(strings.TrimSuffix(out, "\x00"), "\x00") {
		if p != "" {
			changes = append(changes, Change{Path: p, Status: "?"})
		}
	}
	return changes, nil
}

// fileDiffContext is the number of context lines asked of git. It is larger
// than any file the viewer returns, so the single hunk holds the whole file
// with the deleted lines in place, which is what the viewer draws.
const fileDiffContext = 1000000

// FileDiff returns the change status of one file against base (as in Changes)
// and, for a tracked file that changed, its patch with the whole file as
// context. An untracked file has status "?" and no patch: all its lines are
// new. An unchanged file has an empty status. rel must already be cleaned.
func (w Worktrees) FileDiff(ctx context.Context, path, base, rel string) (status, diff string, err error) {
	changes, err := w.Changes(ctx, path, base)
	if err != nil {
		return "", "", err
	}
	for _, c := range changes {
		if c.Path == rel {
			status = c.Status
		}
	}
	if status == "" || status == "?" {
		return status, "", nil
	}
	diff, err = w.git(ctx, path, "diff", "--no-color", "--no-ext-diff", "--no-renames",
		"-U"+strconv.Itoa(fileDiffContext), "--end-of-options", base, "--", rel)
	return status, diff, err
}

// RecreatedWorktreeNote is what the host puts before the first message after
// a recreate (design 4.5). Nothing else tells the agent that its directory
// came back on another branch, and one that finds its old worktree gone makes
// one of its own, which Merge does not see.
func RecreatedWorktreeNote(path, branch string) string {
	return "milepost recreated your worktree after the task was finished: work in " + path +
		" on the new branch " + branch + ", which starts from the latest default branch," +
		" not from your earlier branch. Do not create another worktree or branch for this work.\n\n---\n"
}

// RestoredWorktreeNote is RecreatedWorktreeNote for a worktree that came back
// on its own branch after its directory was removed by hand.
func RestoredWorktreeNote(path, branch string) string {
	return "milepost restored your worktree after its directory was removed: work in " + path +
		" on your earlier branch " + branch + ", with your committed work. Uncommitted changes are lost." +
		" Do not create another worktree or branch for this work.\n\n---\n"
}

// CleanIgnored deletes the files and directories of the worktree at path that
// git ignores (caches, build output) and returns how many bytes that freed.
// Tracked files and files that are not ignored stay. A single -f leaves
// submodules and nested repositories alone: their ignored files are not ours
// to judge. Nothing is removed when path is not a worktree.
func (w Worktrees) CleanIgnored(ctx context.Context, path string, localFiles []string) (freed int64, found bool, err error) {
	// A linked worktree has a .git file; a directory is a main checkout, whose
	// ignored files are not a session's to remove.
	if fi, err := os.Lstat(filepath.Join(path, ".git")); err != nil || !fi.Mode().IsRegular() {
		return 0, false, nil
	}
	// List first: git clean reports no sizes, and the owner is told how much
	// space the cleanup freed. ls-files with -z is not translated or quoted,
	// unlike the "Would remove" lines of git clean -n.
	out, err := w.git(ctx, path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return 0, false, err
	}
	// The local files setting copies ignored files back after a cleanup, so
	// they do not count: with them a project would be cleaned on every restart.
	local := map[string]bool{}
	for _, pat := range localFiles {
		matches, _ := filepath.Glob(filepath.Join(path, pat))
		for _, m := range matches {
			if rel, err := filepath.Rel(path, m); err == nil {
				local[rel] = true
			}
		}
	}
	for _, rel := range strings.Split(out, "\x00") {
		if rel != "" && !local[rel] && !holdsLocal(rel, local) {
			found = true
			freed += diskSize(filepath.Join(path, rel))
		}
	}
	if !found {
		return 0, false, nil
	}
	if _, err := w.git(ctx, path, "clean", "-dfX"); err != nil {
		return 0, true, err
	}
	return freed, true, nil
}

// holdsLocal reports whether rel, an ignored directory as ls-files lists it
// (with a trailing slash), contains one of the local files.
func holdsLocal(rel string, local map[string]bool) bool {
	if !strings.HasSuffix(rel, "/") {
		return false
	}
	for l := range local {
		if strings.HasPrefix(l, rel) {
			return true
		}
	}
	return false
}

// diskSize is the total size of the regular files under p, without following
// symlinks. Entries it cannot read count as zero.
func diskSize(p string) int64 {
	var n int64
	_ = filepath.WalkDir(p, func(_ string, d os.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type().IsRegular() {
			if fi, err := d.Info(); err == nil {
				n += fi.Size()
			}
		}
		return nil
	})
	return n
}

// ListLinked returns the linked worktrees that git lists for repo, without the
// main checkout (the first entry). A worktree whose directory is gone
// (prunable) is left out.
func (w Worktrees) ListLinked(ctx context.Context, repo string) ([]Worktree, error) {
	out, err := w.git(ctx, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var list []Worktree
	var cur *Worktree
	flush := func() {
		if cur != nil && cur.Path != "" {
			list = append(list, *cur)
		}
		cur = nil
	}
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimRight(line, "\r")
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, "worktree "):
			flush()
			cur = &Worktree{Path: strings.TrimPrefix(line, "worktree ")}
		case cur != nil && strings.HasPrefix(line, "branch "):
			cur.Branch = strings.TrimPrefix(strings.TrimPrefix(line, "branch "), "refs/heads/")
		}
	}
	flush()
	if len(list) > 0 {
		list = list[1:]
	}
	linked := list[:0]
	for _, l := range list {
		if isDir(l.Path) {
			linked = append(linked, l)
		}
	}
	return linked, nil
}

// IgnoredSize is the size of the files git ignores in the worktree at path,
// counted as CleanIgnored counts them but with local files included, and
// without removing anything.
func (w Worktrees) IgnoredSize(ctx context.Context, path string) (int64, error) {
	out, err := w.git(ctx, path, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return 0, err
	}
	var n int64
	for _, rel := range strings.Split(out, "\x00") {
		if rel != "" {
			n += diskSize(filepath.Join(path, rel))
		}
	}
	return n, nil
}

// Dirty reports whether the worktree has uncommitted or untracked changes,
// by the test Remove applies.
func (w Worktrees) Dirty(ctx context.Context, path string) (bool, error) {
	out, err := w.git(ctx, path, "status", "--porcelain", "--ignore-submodules=none")
	if err != nil {
		return false, err
	}
	return strings.TrimSpace(out) != "", nil
}
