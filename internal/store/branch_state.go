package store

import (
	"context"
	"database/sql"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// branchStander is the part of gitstate.Git the disk screen needs. An
// evaluator without it (a fake) leaves every branch unknown.
type branchStander interface {
	Standings(ctx context.Context, repoPath string, branches []string) []gitstate.Standing
}

// BranchStates says for each local branch of the repository whether its work
// is in main (model.BranchState values), in order. A squash or rebase merge
// leaves no trace in git, so a branch git calls not merged is looked up among
// the merged pull requests by its exact tip: commits made after the merge do
// not count as merged. git reads the repository, nil for one on the server's own
// machine.
func (s *Store) BranchStates(ctx context.Context, git gitstate.Evaluator, repoPath string, branches []string) ([]string, error) {
	out := make([]string, len(branches))
	if git == nil {
		git = s.git
	}
	g, ok := git.(branchStander)
	if !ok {
		for i := range out {
			out[i] = model.BranchUnknown
		}
		return out, nil
	}
	standings := g.Standings(ctx, repoPath, branches)
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		for i, st := range standings {
			out[i] = st.State
			if st.State != model.BranchNotMerged {
				continue
			}
			var merged bool
			if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM pull_requests WHERE state = ? AND head_sha = ?)`,
				model.PRStateMerged, st.Tip).Scan(&merged); err != nil {
				return err
			}
			if merged {
				out[i] = model.BranchPRMerged
			}
		}
		return nil
	})
	return out, err
}
