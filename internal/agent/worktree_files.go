package agent

import (
	"context"
	"io/fs"
	"os"
	"slices"
	"strings"
)

// A list of files that a runner sends is the result of a job, whose size the
// server limits (runnerResultBodyLimit), and the browser builds a tree of it.
const (
	maxWorktreeFiles     = 50_000
	maxWorktreeFileBytes = 4 << 20
)

// WorktreeFiles is every file of a worktree that git does not ignore.
type WorktreeFiles struct {
	Files     []string `json:"files" doc:"Paths relative to the worktree, in order"`
	Truncated bool     `json:"truncated,omitempty" doc:"The worktree has more files than the list"`
}

// Files implements WorktreeRunner.
func (w Worktrees) Files(ctx context.Context, path string) (WorktreeFiles, error) {
	out, err := w.git(ctx, path, "ls-files", "--cached", "--others", "--exclude-standard", "-z", "--")
	if err != nil {
		return WorktreeFiles{}, err
	}
	files := strings.FieldsFunc(out, func(r rune) bool { return r == 0 })
	slices.Sort(files)
	files = slices.Compact(files) // an unmerged file is in the index more than once
	r, err := os.OpenRoot(path)
	if err != nil {
		return WorktreeFiles{}, err
	}
	defer func() { _ = r.Close() }()
	// The index also has files deleted from the worktree, and submodules. A
	// repository inside the worktree is listed as a directory.
	files = slices.DeleteFunc(files, func(p string) bool {
		fi, err := r.Lstat(p)
		return err != nil || !fi.Mode().IsRegular() && fi.Mode()&fs.ModeSymlink == 0
	})
	return cutFiles(files, maxWorktreeFiles, maxWorktreeFileBytes), nil
}

// cutFiles keeps the first files, up to a number of them and of bytes.
func cutFiles(files []string, count, bytes int) WorktreeFiles {
	n := 0
	for n < len(files) && n < count && len(files[n]) <= bytes {
		bytes -= len(files[n])
		n++
	}
	return WorktreeFiles{Files: files[:n], Truncated: n < len(files)}
}
