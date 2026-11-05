package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/fuda/internal/model"
)

// reservedBranches name no feature branch, so recording one is a mistake.
var reservedBranches = map[string]bool{"main": true, "master": true, "HEAD": true}

var shaPattern = regexp.MustCompile(`^[0-9a-f]{7,40}$`)

// badBranchChars are rejected anywhere in a branch name. They are the ones
// git forbids in ref names plus whitespace and control characters.
const badBranchChars = " ~^:?*[\\\x7f"

// normalizeBranch trims and validates a branch name.
func normalizeBranch(raw string) (string, error) {
	b := strings.TrimSpace(raw)
	b = strings.TrimPrefix(b, "refs/heads/")
	switch {
	case b == "":
		return "", fmt.Errorf("%w: branch is required", ErrInvalid)
	case reservedBranches[b]:
		return "", fmt.Errorf("%w: %q is not a feature branch", ErrInvalid, b)
	case strings.HasPrefix(b, "-") || strings.HasPrefix(b, "/") || strings.HasSuffix(b, "/") ||
		strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") ||
		strings.Contains(b, "..") || strings.Contains(b, "//") || strings.Contains(b, "@{"):
		return "", fmt.Errorf("%w: invalid branch name %q", ErrInvalid, raw)
	}
	for _, r := range b {
		if r < 0x20 || strings.ContainsRune(badBranchChars, r) {
			return "", fmt.Errorf("%w: invalid branch name %q", ErrInvalid, raw)
		}
	}
	return b, nil
}

// normalizeHeadSHA validates an optional commit SHA (7 to 40 hex characters).
func normalizeHeadSHA(raw string) (string, error) {
	sha := strings.ToLower(strings.TrimSpace(raw))
	if sha == "" {
		return "", nil
	}
	if !shaPattern.MatchString(sha) {
		return "", fmt.Errorf("%w: head_sha must be 7 to 40 hex characters: %q", ErrInvalid, raw)
	}
	return sha, nil
}

// loadBranches returns the branches of a task, oldest first. A branch whose
// merge reached origin/main already has its final Merge; the others have a
// zero Merge that fillBranchMerge computes from git.
func loadBranches(tx *sql.Tx, taskID string) ([]model.TaskBranch, error) {
	rows, err := tx.Query(
		`SELECT id, task_id, branch, head_sha, agent_id, actor, merge_commit, created_at, updated_at
		 FROM task_branches WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.TaskBranch{}
	for rows.Next() {
		var b model.TaskBranch
		var mergeCommit, created, updated string
		if err := rows.Scan(&b.ID, &b.TaskID, &b.Branch, &b.HeadSHA, &b.AgentID, &b.Actor, &mergeCommit, &created, &updated); err != nil {
			return nil, err
		}
		if b.CreatedAt, b.UpdatedAt, err = parseTimes(created, updated); err != nil {
			return nil, err
		}
		if mergeCommit != "" {
			b.Merge = model.BranchMerge{Stage: model.BranchStagePushed, MergeCommit: mergeCommit, Tip: b.HeadSHA, Known: true}
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

// fillBranchMerge computes the merge state of branches that are not final yet.
// It runs outside any transaction because git can be slow. A branch that
// reached origin/main is stored so later reads skip git (best effort: a failed
// write only costs a recheck).
func (s *Store) fillBranchMerge(ctx context.Context, repoPath string, branches []model.TaskBranch) {
	for i := range branches {
		b := &branches[i]
		if b.Merge.Stage != "" {
			continue
		}
		b.Merge = s.git.Evaluate(ctx, repoPath, b.Branch, b.HeadSHA)
		if b.Merge.Stage != model.BranchStagePushed {
			continue
		}
		_ = s.withTx(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE task_branches SET merge_commit = ? WHERE id = ? AND merge_commit = ''`, b.Merge.MergeCommit, b.ID)
			return err
		})
	}
}

// RecordBranch records a branch on a task. Recording the same branch again
// only fills in a head SHA or agent ID, so it writes no activity or event and
// an agent can repeat the call safely. It reports whether the record is new.
func (s *Store) RecordBranch(ctx context.Context, actor string, id model.DisplayID, in model.RecordBranchInput) (bool, error) {
	branch, err := normalizeBranch(in.Branch)
	if err != nil {
		return false, err
	}
	sha, err := normalizeHeadSHA(in.HeadSHA)
	if err != nil {
		return false, err
	}
	var created bool
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var n int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM task_branches WHERE task_id = ? AND branch = ?`, t.ID, branch).Scan(&n); err != nil {
			return err
		}
		created = n == 0
		now := nowString()
		// merge_commit is only final for the SHA it was computed from, so a new
		// SHA must clear it (the SET list reads the old head_sha).
		if _, err := tx.Exec(
			`INSERT INTO task_branches (id, task_id, branch, head_sha, agent_id, actor, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (task_id, branch) DO UPDATE SET
			   merge_commit = CASE WHEN excluded.head_sha <> '' AND excluded.head_sha <> task_branches.head_sha THEN '' ELSE task_branches.merge_commit END,
			   head_sha = CASE WHEN excluded.head_sha <> '' THEN excluded.head_sha ELSE task_branches.head_sha END,
			   agent_id = CASE WHEN excluded.agent_id <> '' THEN excluded.agent_id ELSE task_branches.agent_id END,
			   updated_at = excluded.updated_at`,
			ulid.Make().String(), t.ID, branch, sha, in.AgentID, actor, now, now); err != nil {
			return fmt.Errorf("insert branch: %w", err)
		}
		if !created {
			return nil
		}
		if err := appendActivity(tx, t.ID, actor, "branch", nil, &branch); err != nil {
			return err
		}
		return appendEvent(tx, actor, "branch.added", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "branch": branch})
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// RemoveBranch removes a recorded branch from a task.
func (s *Store) RemoveBranch(ctx context.Context, actor string, id model.DisplayID, branchID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var branch string
		if err := tx.QueryRow(`SELECT branch FROM task_branches WHERE id = ? AND task_id = ?`, branchID, t.ID).Scan(&branch); err != nil {
			return notFoundIfNoRows(err, "branch "+branchID)
		}
		if _, err := tx.Exec(`DELETE FROM task_branches WHERE id = ? AND task_id = ?`, branchID, t.ID); err != nil {
			return fmt.Errorf("delete branch: %w", err)
		}
		if err := appendActivity(tx, t.ID, actor, "branch", &branch, nil); err != nil {
			return err
		}
		return appendEvent(tx, actor, "branch.removed", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "branch": branch})
	})
}

// projectRepoPath returns the project's repo_path, or "" when unset.
func projectRepoPath(tx *sql.Tx, projectID string) (string, error) {
	var p sql.NullString
	if err := tx.QueryRow(`SELECT repo_path FROM projects WHERE id = ?`, projectID).Scan(&p); err != nil {
		return "", err
	}
	return p.String, nil
}
