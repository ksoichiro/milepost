package agent

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/ksoichiro/milepost/internal/store"
)

func TestRestrictedRepoPath(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	inside := filepath.Join(root, "repo")
	outside := t.TempDir()
	if err := os.Mkdir(inside, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(root, "escape")
	if err := os.Symlink(outside, link); err != nil {
		t.Fatal(err)
	}
	m := &Manager{cfg: ManagerConfig{RestrictedRepoRoot: root}}
	for _, tc := range []struct {
		name, path string
		invalid    bool
	}{
		{"inside", inside, false}, {"root", root, false}, {"outside", outside, true}, {"symlink escape", link, true}, {"missing", filepath.Join(root, "missing"), true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := m.checkRepoPath(tc.path)
			if errors.Is(err, store.ErrInvalid) != tc.invalid || (!tc.invalid && err != nil) {
				t.Fatalf("checkRepoPath(%q) = %v", tc.path, err)
			}
		})
	}
	m.cfg.RestrictedRepoRoot = ""
	if err := m.checkRepoPath(outside); err != nil {
		t.Fatalf("unrestricted: %v", err)
	}
}
