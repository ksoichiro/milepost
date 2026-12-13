package agent

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/store"
)

// ensureCheckout lets the repos manager clone a missing checkout before a
// session starts (design: fuda-inbox, section 8.3). With a restricted root
// only a path inside it is cloned; checkRepoPath then refuses the rest as
// before.
func (m *Manager) ensureCheckout(ctx context.Context, p *model.Project) error {
	if m.cfg.Repos == nil || p.RepoPath == nil {
		return nil
	}
	if root := m.cfg.RestrictedRepoRoot; root != "" {
		rel, err := filepath.Rel(root, *p.RepoPath)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return nil
		}
	}
	return m.cfg.Repos.EnsureCheckout(ctx, p)
}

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
