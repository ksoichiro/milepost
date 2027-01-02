package agent

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// WorktreeRunner is what the manager needs from the machine that holds the
// worktrees of agent sessions. Paths are paths on that machine. Worktrees is
// the Local Runner's implementation.
//
// Hosts are the other half of a session: Spawner starts one there, and
// HostProcess.Signal stops it.
type WorktreeRunner interface {
	// Making worktrees.
	Fetch(ctx context.Context, repo string)
	EnsureInitialCommit(ctx context.Context, repo, name, description string) (bool, error)
	Create(ctx context.Context, repo, task string) (Worktree, error)
	CreateFrom(ctx context.Context, repo, task string, from Base) (Worktree, error)
	Recreate(ctx context.Context, repo, path, branch string) (Worktree, []string, error)
	Restore(ctx context.Context, repo, path, branch, baseCommit string) (Worktree, []string, error)
	CopyLocalFiles(ctx context.Context, repo, worktree string, files []string) []string

	// Removing and cleaning them.
	Remove(ctx context.Context, repo, path, branch string, deleteBranch bool) error
	RemovePRMerged(ctx context.Context, repo, path, branch, head string) error
	RemoveMerged(ctx context.Context, repo, path, branch, into string) error
	RemoveForce(ctx context.Context, repo, path, branch string) error
	CleanIgnored(ctx context.Context, path string, localFiles []string) (freed int64, found bool, err error)
	// RemoveEmpty removes a directory that holds nothing but directories, and
	// returns store.ErrConflict for anything else.
	RemoveEmpty(ctx context.Context, path string) error

	// Reading them.

	// Check reports what is at path. An error means the runner could not tell,
	// which callers must not take for a worktree that is gone.
	Check(ctx context.Context, path string) (WorktreeState, error)
	// BranchTip returns the commit branch points at, read in the worktree at
	// path, or "" when nothing is at path.
	BranchTip(ctx context.Context, path, branch string) (string, error)
	Changes(ctx context.Context, path, base string) ([]Change, error)
	FileDiff(ctx context.Context, path, base, rel string) (status, diff string, err error)
	// Files lists every file of the worktree at path that git does not ignore.
	Files(ctx context.Context, path string) (WorktreeFiles, error)
	// ReadFile reads the file rel of the worktree at path, and nothing outside
	// the worktree. Change and Diff stay empty.
	ReadFile(ctx context.Context, path, rel string) (FileContent, error)

	// The disk screen.

	ListLinked(ctx context.Context, repo string) ([]Worktree, error)
	// ListUnderRoot returns the resolved paths of the directories two levels
	// below the worktree root, where the worktrees of all projects are made.
	ListUnderRoot(ctx context.Context) ([]string, error)
	// ResolvePaths resolves the links in each path, in order, so paths that
	// git and the store write differently still compare equal.
	ResolvePaths(ctx context.Context, paths []string) ([]string, error)
	// Measure returns the disk use of the directory at path. worktree tells
	// whether git lists it.
	Measure(ctx context.Context, path string, worktree bool) (DiskUsage, error)
	// FreeSpace returns the free and total bytes of the volume that holds the
	// worktree root, or zeros when unknown.
	FreeSpace(ctx context.Context) (free, total uint64)
}

// BranchChecker runs the auto-merge check of a branch. MergeCheck is the Local
// Runner's implementation.
type BranchChecker interface {
	Run(ctx context.Context, in CheckInput) (model.BranchCheck, error)
}

var (
	_ WorktreeRunner = Worktrees{}
	_ BranchChecker  = MergeCheck{}

	// The manager finds these by type assertion, so a method that went missing
	// would turn the feature off without an error.
	_ GitHub     = ghCLI{}
	_ PRFiles    = ghCLI{}
	_ PRChecker  = ghCLI{}
	_ PRRerunner = ghCLI{}
)

// WorktreeState is what a runner found at the path of a worktree.
type WorktreeState struct {
	// Dir is whether a directory is there, and Git whether it has a .git entry.
	Dir, Git bool
}

// DiskUsage is the disk use of one directory of the disk screen.
type DiskUsage struct {
	SizeBytes int64
	// IgnoredBytes and Dirty are read for a worktree only.
	IgnoredBytes int64
	Dirty        bool
	// HoldsFiles is read only for a directory that is not a worktree.
	HoldsFiles bool
}

// Check implements WorktreeRunner.
func (w Worktrees) Check(_ context.Context, path string) (WorktreeState, error) {
	if !isDir(path) {
		return WorktreeState{}, nil
	}
	return WorktreeState{Dir: true, Git: exists(filepath.Join(path, ".git"))}, nil
}

// BranchTip implements WorktreeRunner.
func (w Worktrees) BranchTip(ctx context.Context, path, branch string) (string, error) {
	if !exists(path) {
		return "", nil
	}
	out, err := w.git(ctx, path, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(out), nil
}

// ReadFile implements WorktreeRunner.
func (w Worktrees) ReadFile(_ context.Context, path, rel string) (FileContent, error) {
	return readWorktreeFile(path, rel)
}

// ResolvePaths implements WorktreeRunner.
func (w Worktrees) ResolvePaths(_ context.Context, paths []string) ([]string, error) {
	out := make([]string, len(paths))
	for i, p := range paths {
		out[i] = canonical(p)
	}
	return out, nil
}

// ListUnderRoot implements WorktreeRunner.
func (w Worktrees) ListUnderRoot(context.Context) ([]string, error) {
	if w.Root == "" {
		return nil, nil
	}
	var out []string
	projDirs, _ := os.ReadDir(w.Root)
	for _, pd := range projDirs {
		if !pd.IsDir() {
			continue
		}
		subs, _ := os.ReadDir(filepath.Join(w.Root, pd.Name()))
		for _, sd := range subs {
			if sd.IsDir() {
				out = append(out, canonical(filepath.Join(w.Root, pd.Name(), sd.Name())))
			}
		}
	}
	return out, nil
}

// Measure implements WorktreeRunner. A git failure leaves its field at zero:
// one broken worktree must not hide its size.
func (w Worktrees) Measure(ctx context.Context, path string, worktree bool) (DiskUsage, error) {
	u := DiskUsage{SizeBytes: diskSize(path)}
	if !worktree {
		u.HoldsFiles = holdsFiles(path)
		return u, nil
	}
	if n, err := w.IgnoredSize(ctx, path); err == nil {
		u.IgnoredBytes = n
	}
	if d, err := w.Dirty(ctx, path); err == nil {
		u.Dirty = d
	}
	return u, nil
}

// FreeSpace implements WorktreeRunner. The root may not exist yet, so its
// nearest existing parent is asked.
func (w Worktrees) FreeSpace(context.Context) (free, total uint64) {
	p := w.Root
	for p != "" && !isDir(p) {
		next := filepath.Dir(p)
		if next == p {
			break
		}
		p = next
	}
	var st syscall.Statfs_t
	if p == "" || syscall.Statfs(p, &st) != nil {
		return 0, 0
	}
	bs := uint64(st.Bsize)                                //nolint:gosec // a block size is positive
	return uint64(st.Bavail) * bs, uint64(st.Blocks) * bs //nolint:gosec // block counts are not negative
}

// RemoveEmpty implements WorktreeRunner.
func (w Worktrees) RemoveEmpty(_ context.Context, path string) error {
	fi, err := os.Lstat(path)
	if err != nil || !fi.IsDir() || holdsFiles(path) {
		return fmt.Errorf("%w: %s is not an empty directory", store.ErrConflict, path)
	}
	return os.RemoveAll(path)
}

// holdsFiles reports whether the directory has anything but directories in it.
// Entries it cannot read count as files.
func holdsFiles(dir string) bool {
	found := false
	_ = filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			found = true
			return fs.SkipAll
		}
		return nil
	})
	return found
}
