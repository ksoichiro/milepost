package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/ksoichiro/milepost/internal/model"
)

// RecordAutoMerge remembers that the merge commit sha was made by the gated
// auto-merge of the project of task id. Recording it twice is harmless.
func (s *Store) RecordAutoMerge(ctx context.Context, id model.DisplayID, sha string) error {
	d, err := s.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if !shaPattern.MatchString(sha) {
		return fmt.Errorf("%w: merge commit %q is not a SHA", ErrInvalid, sha)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO auto_merges (project_id, merge_commit, created_at) VALUES (?, ?, ?)
			ON CONFLICT (project_id, merge_commit) DO NOTHING`, d.ProjectID, sha, nowString())
		return err
	})
}

// AutoMergedCommits reads which of the given merge commits of the project
// were made by the auto-merge.
func (s *Store) AutoMergedCommits(ctx context.Context, prefix string, shas []string) (map[string]bool, error) {
	var out map[string]bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		out, err = autoMerges(tx, p.ID, shas)
		return err
	})
	return out, err
}

// autoMerges reads the auto-merged commits among shas, keyed by SHA.
func autoMerges(tx *sql.Tx, projectID string, shas []string) (map[string]bool, error) {
	return mergeSet(tx, "auto_merges", projectID, shas)
}

// mergeSet reads which of shas are in table, a (project_id, merge_commit) set.
func mergeSet(tx *sql.Tx, table, projectID string, shas []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(shas) == 0 {
		return out, nil
	}
	args := make([]any, 0, len(shas)+1)
	args = append(args, projectID)
	for _, sha := range shas {
		args = append(args, sha)
	}
	rows, err := tx.Query(`SELECT merge_commit FROM `+table+`
		 WHERE project_id = ? AND merge_commit IN (?`+strings.Repeat(", ?", len(shas)-1)+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var sha string
		if err := rows.Scan(&sha); err != nil {
			return nil, err
		}
		out[sha] = true
	}
	return out, rows.Err()
}

// RecordOwnerMerge remembers that the merge commit sha was made by the owner
// with Merge or Merge and finish for task id, so the Merged view does not ask
// for a review of what the owner looked at before merging. Recording it twice
// is harmless.
func (s *Store) RecordOwnerMerge(ctx context.Context, id model.DisplayID, sha string) error {
	d, err := s.GetTask(ctx, id)
	if err != nil {
		return err
	}
	if !shaPattern.MatchString(sha) {
		return fmt.Errorf("%w: merge commit %q is not a SHA", ErrInvalid, sha)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO owner_merges (project_id, merge_commit, created_at) VALUES (?, ?, ?)
			ON CONFLICT (project_id, merge_commit) DO NOTHING`, d.ProjectID, sha, nowString())
		return err
	})
}

// ownerMerges reads the owner-made commits among shas, keyed by SHA.
func ownerMerges(tx *sql.Tx, projectID string, shas []string) (map[string]bool, error) {
	return mergeSet(tx, "owner_merges", projectID, shas)
}

// OwnerMergedCommits reads which of the given merge commits of the project
// were made by the owner with Merge or Merge and finish.
func (s *Store) OwnerMergedCommits(ctx context.Context, prefix string, shas []string) (map[string]bool, error) {
	var out map[string]bool
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		out, err = ownerMerges(tx, p.ID, shas)
		return err
	})
	return out, err
}
