package agent

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var defaultLocalFiles = []string{"CLAUDE.local.md", ".claude/settings.local.json"}

func write(t *testing.T, path, content string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, mode); err != nil {
		t.Fatal(err)
	}
}

// localFilesRepo returns a repository ignoring the default local files and a
// worktree of it.
func localFilesRepo(t *testing.T) (repo, wt string) {
	t.Helper()
	repo = newRepo(t)
	write(t, filepath.Join(repo, ".gitignore"), "CLAUDE.local.md\n.claude/settings.local.json\n.claude/*.local.json\n", 0o644)
	gitIn(t, repo, "add", ".gitignore")
	gitIn(t, repo, "commit", "-q", "-m", "ignore")
	w := Worktrees{Root: t.TempDir()}
	created, err := w.Create(context.Background(), repo, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	return repo, created.Path
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestCopyLocalFilesCopiesDefaults(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	write(t, filepath.Join(repo, "CLAUDE.local.md"), "rules\n", 0o600)
	write(t, filepath.Join(repo, ".claude/settings.local.json"), "{}\n", 0o755)
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, defaultLocalFiles)
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	for rel, mode := range map[string]os.FileMode{"CLAUDE.local.md": 0o600, ".claude/settings.local.json": 0o755} {
		src, dst := filepath.Join(repo, rel), filepath.Join(wt, rel)
		if readFile(t, src) != readFile(t, dst) {
			t.Errorf("%s content differs", rel)
		}
		fi, err := os.Stat(dst)
		if err != nil || fi.Mode().Perm() != mode {
			t.Errorf("%s mode = %v, %v; want %v", rel, fi.Mode().Perm(), err, mode)
		}
	}
}

func TestCopyLocalFilesMissingIsSilent(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	if warns := (Worktrees{}).CopyLocalFiles(context.Background(), repo, wt, defaultLocalFiles); len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
}

func TestCopyLocalFilesEmptyListCopiesNothing(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	write(t, filepath.Join(repo, "CLAUDE.local.md"), "rules\n", 0o644)
	if warns := (Worktrees{}).CopyLocalFiles(context.Background(), repo, wt, nil); len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if exists(filepath.Join(wt, "CLAUDE.local.md")) {
		t.Error("file copied with an empty list")
	}
}

func TestCopyLocalFilesGlobInSubdir(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	write(t, filepath.Join(repo, ".claude/a.local.json"), "a", 0o644)
	write(t, filepath.Join(repo, ".claude/b.local.json"), "b", 0o644)
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, []string{".claude/*.local.json"})
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if readFile(t, filepath.Join(wt, ".claude/a.local.json")) != "a" || readFile(t, filepath.Join(wt, ".claude/b.local.json")) != "b" {
		t.Error("glob matches not copied")
	}
}

func TestCopyLocalFilesSkipsTracked(t *testing.T) {
	t.Parallel()
	repo := newRepo(t)
	write(t, filepath.Join(repo, "CLAUDE.local.md"), "committed\n", 0o644)
	gitIn(t, repo, "add", "-f", "CLAUDE.local.md")
	gitIn(t, repo, "commit", "-q", "-m", "track")
	created, err := Worktrees{Root: t.TempDir()}.Create(context.Background(), repo, "MOD-1")
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(repo, "CLAUDE.local.md"), "modified\n", 0o644)
	if warns := (Worktrees{}).CopyLocalFiles(context.Background(), repo, created.Path, defaultLocalFiles); len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if got := readFile(t, filepath.Join(created.Path, "CLAUDE.local.md")); got != "committed\n" {
		t.Errorf("tracked file overwritten: %q", got)
	}
}

func TestCopyLocalFilesSkipsUnignored(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	write(t, filepath.Join(repo, "notes.txt"), "n", 0o644)
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, []string{"notes.txt"})
	if len(warns) != 1 || !strings.Contains(warns[0], "not ignored") || !strings.Contains(warns[0], "notes.txt") {
		t.Fatalf("warnings: %v", warns)
	}
	if exists(filepath.Join(wt, "notes.txt")) {
		t.Error("unignored file copied")
	}
}

func TestCopyLocalFilesSkipsSymlink(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	outside := filepath.Join(t.TempDir(), "outside.md")
	write(t, outside, "secret", 0o644)
	write(t, filepath.Join(repo, "real.md"), "real", 0o644)
	if err := os.Symlink("real.md", filepath.Join(repo, "CLAUDE.local.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(repo, ".claude-link.md")); err != nil {
		t.Fatal(err)
	}
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, []string{"CLAUDE.local.md", ".claude-link.md"})
	if len(warns) != 2 {
		t.Fatalf("warnings: %v", warns)
	}
	for _, rel := range []string{"CLAUDE.local.md", ".claude-link.md"} {
		if exists(filepath.Join(wt, rel)) {
			t.Errorf("%s copied", rel)
		}
	}
}

func TestCopyLocalFilesSkipsEscapingDirectory(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	dir := t.TempDir()
	write(t, filepath.Join(dir, "secret.md"), "secret", 0o644)
	if err := os.Symlink(dir, filepath.Join(repo, "link")); err != nil {
		t.Fatal(err)
	}
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, []string{"link/secret.md"})
	if len(warns) != 1 || !strings.Contains(warns[0], "link/secret.md") {
		t.Fatalf("warnings: %v", warns)
	}
	if exists(filepath.Join(wt, "link")) {
		t.Error("escaping file copied")
	}
}

func TestCopyLocalFilesIgnoresDirectoryMatch(t *testing.T) {
	t.Parallel()
	repo, wt := localFilesRepo(t)
	write(t, filepath.Join(repo, "dir.local/x"), "x", 0o644)
	warns := Worktrees{}.CopyLocalFiles(context.Background(), repo, wt, []string{"dir.local"})
	if len(warns) != 0 {
		t.Fatalf("warnings: %v", warns)
	}
	if exists(filepath.Join(wt, "dir.local")) {
		t.Error("directory copied")
	}
}
