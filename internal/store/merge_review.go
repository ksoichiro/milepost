package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
)

// PutMergedReview marks a merge commit of the project's main branch, replacing
// a mark that is there. sha may be abbreviated; the full SHA is stored. A SHA
// that is not such a merge commit is ErrNotFound. The mark changes no task.
func (s *Store) PutMergedReview(ctx context.Context, actor, prefix, sha string, in model.PutMergedReviewInput) (*model.MergedReview, error) {
	if in.Verdict != model.MergedVerdictOK && in.Verdict != model.MergedVerdictProblem {
		return nil, fmt.Errorf("%w: verdict must be ok or problem", ErrInvalid)
	}
	p, _, full, err := s.mainMerge(ctx, prefix, sha)
	if err != nil {
		return nil, err
	}
	var out *model.MergedReview
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		now := nowString()
		if _, err := tx.Exec(
			`INSERT INTO merge_reviews (project_id, merge_commit, verdict, note, actor, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (project_id, merge_commit) DO UPDATE SET
			   verdict = excluded.verdict, note = excluded.note,
			   actor = excluded.actor, updated_at = excluded.updated_at`,
			p.ID, full, in.Verdict, in.Note, actor, now, now); err != nil {
			return fmt.Errorf("upsert merge review: %w", err)
		}
		reviews, err := mergeReviews(tx, p.ID, []string{full})
		if err != nil {
			return err
		}
		out = reviews[full]
		return appendEvent(tx, actor, "merge_review.set", p.ID, nil,
			map[string]any{"prefix": p.Prefix, "merge_commit": full, "verdict": in.Verdict})
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteMergedReview removes the mark from a merge commit of the project's
// main branch. Removing a mark that is not there is not an error, but a SHA
// that is not such a merge commit is ErrNotFound.
func (s *Store) DeleteMergedReview(ctx context.Context, actor, prefix, sha string) error {
	p, _, full, err := s.mainMerge(ctx, prefix, sha)
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`DELETE FROM merge_reviews WHERE project_id = ? AND merge_commit = ?`, p.ID, full)
		if err != nil {
			return fmt.Errorf("delete merge review: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil || n == 0 {
			return err
		}
		return appendEvent(tx, actor, "merge_review.removed", p.ID, nil,
			map[string]any{"prefix": p.Prefix, "merge_commit": full})
	})
}

// mainMerge resolves sha to the full SHA of a merge commit on the project's
// main branch. git runs outside any transaction, because it can take seconds.
func (s *Store) mainMerge(ctx context.Context, prefix, sha string) (*model.Project, repository, string, error) {
	var p *model.Project
	if err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		p, err = projectByPrefix(tx, prefix)
		return err
	}); err != nil {
		return nil, repository{}, "", err
	}
	repo, err := s.repositoryOf(ctx, p.ID, p.RepoPath)
	if err != nil {
		return nil, repo, "", err
	}
	notMerge := fmt.Errorf("%w: merge commit %s", ErrNotFound, sha)
	m, ok := repo.git.(gitstate.MergeChecker)
	if !ok || (repo.path == "" && !repo.remote) {
		return nil, repo, "", notMerge
	}
	full, err := m.MainMerge(ctx, repo.path, sha)
	if err != nil {
		return nil, repo, "", err
	}
	if full == "" {
		return nil, repo, "", notMerge
	}
	return p, repo, full, nil
}

// mergeReviews reads the marks of the given merge commits, keyed by SHA.
func mergeReviews(tx *sql.Tx, projectID string, shas []string) (map[string]*model.MergedReview, error) {
	out := map[string]*model.MergedReview{}
	if len(shas) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(shas)+1)
	args = append(args, projectID)
	for _, sha := range shas {
		args = append(args, sha)
	}
	rows, err := tx.Query(
		`SELECT merge_commit, verdict, note, actor, created_at, updated_at FROM merge_reviews
		 WHERE project_id = ? AND merge_commit IN (?`+strings.Repeat(", ?", len(shas)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sha, created, updated string
		r := &model.MergedReview{}
		if err := rows.Scan(&sha, &r.Verdict, &r.Note, &r.Actor, &created, &updated); err != nil {
			return nil, err
		}
		if r.CreatedAt, r.UpdatedAt, err = parseTimes(created, updated); err != nil {
			return nil, err
		}
		out[sha] = r
	}
	return out, rows.Err()
}

// fillMergeReviews sets Review on the merges that reached main and have a mark.
// It is best effort, like the git judgement it follows: a failed read leaves
// the branches without a mark instead of failing the whole view.
func (s *Store) fillMergeReviews(ctx context.Context, projectID string, merges []*model.BranchMerge) {
	var shas []string
	for _, m := range merges {
		if m.MergeCommit != "" {
			shas = append(shas, m.MergeCommit)
		}
	}
	if len(shas) == 0 {
		return
	}
	var reviews map[string]*model.MergedReview
	var owner map[string]bool
	if err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		if reviews, err = mergeReviews(tx, projectID, shas); err != nil {
			return err
		}
		owner, err = ownerMerges(tx, projectID, shas)
		return err
	}); err != nil {
		return
	}
	for _, m := range merges {
		m.Review = reviews[m.MergeCommit]
		m.OwnerMerged = owner[m.MergeCommit]
	}
}
