package agent

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ksoichiro/fuda/internal/store"
)

func (m *Manager) checkRepoPath(repo string) error {
	root := m.cfg.RestrictedRepoRoot
	if root == "" {
		return nil
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("%w: cannot resolve data directory: %v", store.ErrInvalid, err)
	}
	resolvedRepo, err := filepath.EvalSymlinks(repo)
	if err != nil {
		return fmt.Errorf("%w: cannot resolve repository path: %v", store.ErrInvalid, err)
	}
	rel, err := filepath.Rel(resolvedRoot, resolvedRepo)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("%w: repository path must be inside the data directory when stub mode has no token", store.ErrInvalid)
	}
	return nil
}
