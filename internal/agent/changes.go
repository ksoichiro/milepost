package agent

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// maxChangesBytes bounds what one list of changes reads to hash files and to
// count the lines of untracked ones. An agent can leave any amount of output
// behind, and the list is asked for after every turn.
const maxChangesBytes = 32 * 1024 * 1024

// Changes lists the files that differ from base: committed and uncommitted
// changes of tracked files, plus untracked files (design 4.13), each with its
// line counts and a digest (files changed design 4).
func (w Worktrees) Changes(ctx context.Context, path, base string) ([]Change, error) {
	changes, err := w.trackedChanges(ctx, path, base)
	if err != nil {
		return nil, err
	}
	// The counts are an extra: without them the list is still right.
	if out, err := w.git(ctx, path, "diff", "--numstat", "--find-renames", "-z", "--end-of-options", base, "--"); err == nil {
		addCounts(changes, out)
	}
	untracked, err := w.untracked(ctx, path)
	if err != nil {
		return nil, err
	}
	changes = mergeUntracked(changes, untracked)
	describeFiles(path, changes)
	return changes, nil
}

// trackedChanges lists the tracked files that differ from base.
func (w Worktrees) trackedChanges(ctx context.Context, path, base string) ([]Change, error) {
	out, err := w.git(ctx, path, "diff", "--name-status", "--find-renames", "-z", "--end-of-options", base, "--")
	if err != nil {
		return nil, err
	}
	changes := []Change{}
	f := strings.Split(strings.TrimSuffix(out, "\x00"), "\x00")
	for i := 0; out != "" && i+1 < len(f); i += 2 {
		c := Change{Path: f[i+1], Status: f[i][:1]}
		// A rename (its status carries a score, as in R087) names both paths.
		if c.Status == "R" && i+2 < len(f) {
			c.OldPath, c.Path = f[i+1], f[i+2]
			i++
		}
		changes = append(changes, c)
	}
	return changes, nil
}

// untracked lists the untracked files that are not ignored, all of them or
// those that match the pathspecs.
func (w Worktrees) untracked(ctx context.Context, path string, pathspecs ...string) ([]string, error) {
	out, err := w.git(ctx, path, append([]string{"ls-files", "--others", "--exclude-standard", "-z", "--"}, pathspecs...)...)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}

// mergeUntracked appends the untracked files. One that was only removed from
// the index is a deletion to git as well; it is on disk, so it is listed once,
// as untracked.
func mergeUntracked(changes []Change, paths []string) []Change {
	there := make(map[string]bool, len(paths))
	for _, p := range paths {
		there[p] = true
	}
	out := make([]Change, 0, len(changes)+len(paths))
	for _, c := range changes {
		if !there[c.Path] {
			out = append(out, c)
		}
	}
	for _, p := range paths {
		out = append(out, Change{Path: p, Status: "?"})
	}
	return out
}

// addCounts fills in the line counts of a "git diff --numstat -z" output. An
// entry is "added TAB deleted TAB path", and for a rename the path is empty
// and the old and the new one follow as entries of their own.
func addCounts(changes []Change, numstat string) {
	at := make(map[string]*Change, len(changes))
	for i := range changes {
		at[changes[i].Path] = &changes[i]
	}
	f := strings.Split(numstat, "\x00")
	for i := 0; i < len(f); i++ {
		part := strings.SplitN(f[i], "\t", 3)
		if len(part) != 3 {
			continue
		}
		name := part[2]
		if name == "" && i+2 < len(f) {
			name = f[i+2]
			i += 2
		}
		c := at[name]
		if c == nil {
			continue
		}
		added, errAdded := strconv.Atoi(part[0])
		deleted, errDeleted := strconv.Atoi(part[1])
		if errAdded != nil || errDeleted != nil { // "-" for a binary file
			c.Binary = true
			continue
		}
		c.Additions, c.Deletions = &added, &deleted
	}
}

// describeFiles sets the digests, and the line counts of untracked files. What
// cannot be read stays without them.
func describeFiles(root string, changes []Change) {
	r, err := os.OpenRoot(root)
	if err != nil {
		return
	}
	defer func() { _ = r.Close() }()
	budget := int64(maxChangesBytes)
	for i := range changes {
		describeFile(r, &changes[i], &budget)
	}
}

func describeFile(r *os.Root, c *Change, budget *int64) {
	if c.Status == "D" {
		c.Digest = "deleted"
		return
	}
	fi, err := r.Lstat(c.Path)
	if err != nil {
		return
	}
	if fi.Mode()&fs.ModeSymlink != 0 {
		if target, err := r.Readlink(c.Path); err == nil {
			c.Digest = digest([]byte("link:" + target))
		}
		return
	}
	if !fi.Mode().IsRegular() {
		return
	}
	if fi.Size() > MaxFileBytes || fi.Size() > *budget {
		c.Digest = digest(fmt.Appendf(nil, "stat:%d:%d", fi.Size(), fi.ModTime().UnixNano()))
		return
	}
	// O_NONBLOCK as in readWorktreeFile: a FIFO may have taken the file's place.
	f, err := r.OpenFile(c.Path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, MaxFileBytes))
	if err != nil {
		return
	}
	*budget -= int64(len(data))
	c.Digest = digest(data)
	if c.Status != "?" {
		return
	}
	if bytes.IndexByte(data, 0) >= 0 {
		c.Binary = true
		return
	}
	lines, none := bytes.Count(data, []byte("\n")), 0
	if len(data) > 0 && data[len(data)-1] != '\n' {
		lines++
	}
	c.Additions, c.Deletions = &lines, &none
}

func digest(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:8])
}

// fileDiffContext is the number of context lines asked of git. It is larger
// than any file the viewer returns, so the single hunk holds the whole file
// with the deleted lines in place, which is what the viewer draws.
const fileDiffContext = 1000000

// FileDiff returns the change status of one file against base (as in Changes)
// and, for a tracked file that changed, its patch with the whole file as
// context; a renamed file is compared with its earlier path. An untracked file
// has status "?" and no patch: all its lines are new. An unchanged file has an
// empty status. The patch is empty too when the earlier version is over
// MaxFileBytes. rel must already be cleaned.
func (w Worktrees) FileDiff(ctx context.Context, path, base, rel string) (status, diff string, err error) {
	c, err := w.change(ctx, path, base, rel)
	if err != nil || c.Status == "" || c.Status == "?" {
		return c.Status, "", err
	}
	old, specs := rel, []string{literal(rel)}
	if c.OldPath != "" {
		old, specs = c.OldPath, append(specs, literal(c.OldPath))
	}
	if c.Status != "A" {
		// A failure (a submodule has no blob here) leaves the decision to git diff.
		if out, err := w.git(ctx, path, "cat-file", "-s", "--end-of-options", base+":"+old); err == nil {
			if size, err := strconv.ParseInt(strings.TrimSpace(out), 10, 64); err == nil && size > MaxFileBytes {
				return c.Status, "", nil
			}
		}
	}
	diff, err = w.git(ctx, path, append([]string{"diff", "--no-color", "--no-ext-diff", "--find-renames",
		"-U" + strconv.Itoa(fileDiffContext), "--end-of-options", base, "--"}, specs...)...)
	return c.Status, diff, err
}

// change is the entry of one file in Changes, without counts and digest. The
// status is empty when the file did not change.
func (w Worktrees) change(ctx context.Context, path, base, rel string) (Change, error) {
	changes, err := w.trackedChanges(ctx, path, base)
	if err != nil {
		return Change{}, err
	}
	var found Change
	for _, c := range changes {
		if c.Path == rel {
			found = c
		}
	}
	// "D" can be an untracked file too, see mergeUntracked.
	if found.Status != "" && found.Status != "D" {
		return found, nil
	}
	untracked, err := w.untracked(ctx, path, literal(rel))
	if err != nil {
		return Change{}, err
	}
	for _, p := range untracked {
		if p == rel {
			return Change{Path: rel, Status: "?"}, nil
		}
	}
	return found, nil
}

// literal keeps git from reading a path such as "[id].tsx" as a pattern.
func literal(rel string) string { return ":(literal)" + rel }
