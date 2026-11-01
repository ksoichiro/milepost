package agent

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// CopyLocalFiles copies the files of repo that match patterns (filepath.Glob
// syntax, relative to repo) into the worktree at wtPath. Only git-ignored
// regular files are copied, and never over a file that exists already, so
// tracked files and anything outside the repository stay untouched. It returns
// a warning for every match it skipped for a reason the owner may care about;
// it never fails the caller.
func (w Worktrees) CopyLocalFiles(ctx context.Context, repo, wtPath string, patterns []string) []string {
	var warns []string
	root := canonical(repo)
	seen := map[string]bool{}
	var matches []string
	for _, pat := range patterns {
		found, err := filepath.Glob(filepath.Join(repo, pat))
		if err != nil {
			warns = append(warns, fmt.Sprintf("%s: invalid pattern: %v", pat, err))
			continue
		}
		for _, m := range found {
			if !seen[m] {
				seen[m] = true
				matches = append(matches, m)
			}
		}
	}
	sort.Strings(matches)
	for _, m := range matches {
		rel, err := filepath.Rel(repo, m)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if msg := w.copyLocalFile(ctx, root, m, rel, wtPath); msg != "" {
			warns = append(warns, rel+": "+msg)
		}
	}
	return warns
}

// copyLocalFile copies one match and returns why it was skipped, or "" when it
// was copied or skipped silently.
func (w Worktrees) copyLocalFile(ctx context.Context, root, src, rel, wtPath string) string {
	fi, err := os.Lstat(src)
	if err != nil {
		return err.Error()
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return "is a symbolic link, not copied"
	}
	if !fi.Mode().IsRegular() {
		return "" // directories and special files are ignored
	}
	// A symlinked parent directory can lead outside the repository even
	// though the file itself is regular.
	resolved, err := filepath.EvalSymlinks(src)
	if err != nil {
		return err.Error()
	}
	if r, err := filepath.Rel(root, resolved); err != nil || r == ".." || strings.HasPrefix(r, ".."+string(filepath.Separator)) {
		return "resolves outside the repository, not copied"
	}
	dst := filepath.Join(wtPath, rel)
	// Lstat: a dangling symlink at the destination counts as existing too.
	if _, err := os.Lstat(dst); err == nil {
		return "" // a tracked file, checked out by git, is never overwritten
	}
	ignored, err := checkIgnored(ctx, wtPath, rel)
	if err != nil {
		return "git check-ignore failed, not copied: " + err.Error()
	}
	if !ignored {
		return "not ignored by git, not copied"
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "create directory: " + err.Error()
	}
	if err := copyFile(src, dst, fi.Mode().Perm()); err != nil {
		return "copy: " + err.Error()
	}
	return ""
}

// checkIgnored runs git check-ignore itself instead of through Worktrees.git:
// the wrapper hides the exit status, and 1 (not ignored) must be told apart
// from 128 (a real error). It therefore bypasses the Git field.
func checkIgnored(ctx context.Context, dir, rel string) (bool, error) {
	cmd := exec.CommandContext(ctx, "git", "-C", dir, "check-ignore", "-q", "--", rel)
	err := cmd.Run()
	if err == nil {
		return true, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return false, nil
	}
	return false, err
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer func() { _ = in.Close() }()
	// O_EXCL keeps a file that appeared since the Lstat from being overwritten.
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(dst)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(dst)
		return err
	}
	// The umask may have masked bits off at creation.
	return os.Chmod(dst, mode)
}
