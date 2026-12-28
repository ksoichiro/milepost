package runner_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/runner"
)

func TestLocalCheckDir(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := (runner.Local{}).CheckDir(t.Context(), dir); err != nil {
		t.Errorf("directory: %v", err)
	}
	if err := (runner.Local{}).CheckDir(t.Context(), file); err == nil || err.Error() != "not a directory" {
		t.Errorf("file: %v", err)
	}
	if err := (runner.Local{}).CheckDir(t.Context(), filepath.Join(dir, "gone")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing path: %v", err)
	}
}

func TestLocalReadsRepository(t *testing.T) {
	repo := t.TempDir()
	for _, args := range [][]string{
		{"init", "-q", "-b", "main"},
		{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", "init"},
		{"remote", "add", "origin", "git@github.com:acme/widgets.git"},
	} {
		if out, err := exec.CommandContext(t.Context(), "git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	if got, err := (runner.Local{}).MainBranch(t.Context(), repo); err != nil || got != "main" {
		t.Errorf("MainBranch = %q, %v", got, err)
	}
	if got := (runner.Local{}).OriginURL(t.Context(), repo); got != "https://github.com/acme/widgets" {
		t.Errorf("OriginURL = %q", got)
	}
	if got := (runner.Local{}).OriginURL(t.Context(), t.TempDir()); got != "" {
		t.Errorf("OriginURL without a repository = %q", got)
	}
}
