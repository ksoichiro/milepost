package store

import (
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/gitstate"
	"github.com/ksoichiro/milepost/internal/model"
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
		`SELECT id, task_id, branch, head_sha, agent_id, actor, merge_commit, created_at, updated_at,
		   check_sha, check_outcome, check_reason, check_command, check_exit_code, check_log, check_finished_at
		 FROM task_branches WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.TaskBranch{}
	for rows.Next() {
		var b model.TaskBranch
		var mergeCommit, created, updated, checkFinished string
		var c model.BranchCheck
		if err := rows.Scan(&b.ID, &b.TaskID, &b.Branch, &b.HeadSHA, &b.AgentID, &b.Actor, &mergeCommit, &created, &updated,
			&c.SHA, &c.Outcome, &c.Reason, &c.Command, &c.ExitCode, &c.LogTail, &checkFinished); err != nil {
			return nil, err
		}
		if b.CreatedAt, b.UpdatedAt, err = parseTimes(created, updated); err != nil {
			return nil, err
		}
		if c.SHA != "" {
			if c.FinishedAt, err = parseTime(checkFinished); err != nil {
				return nil, err
			}
			b.Check = &c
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
func (s *Store) fillBranchMerge(ctx context.Context, repo repository, branches []model.TaskBranch) {
	for i := range branches {
		b := &branches[i]
		if b.Merge.Stage != "" {
			markStaleCheck(b)
			continue
		}
		b.Merge = repo.git.Evaluate(ctx, repo.path, b.Branch, b.HeadSHA)
		markStaleCheck(b)
		if b.Merge.Stage != model.BranchStagePushed {
			continue
		}
		_ = s.withTx(ctx, func(tx *sql.Tx) error {
			_, err := tx.Exec(`UPDATE task_branches SET merge_commit = ? WHERE id = ? AND merge_commit = ''`, b.Merge.MergeCommit, b.ID)
			return err
		})
	}
}

// markStaleCheck marks a check that ran for another tip than the branch's
// current one. Without a known tip nothing shows that the result applies, so
// it is stale too.
func markStaleCheck(b *model.TaskBranch) {
	if b.Check == nil {
		return
	}
	tip := b.Merge.Tip
	if tip == "" {
		tip = b.HeadSHA
	}
	b.Check.Stale = tip == "" || tip != b.Check.SHA
}

// SetBranchCheck stores the result of an auto-merge check on a recorded
// branch, replacing the previous one. It writes no activity: what the result
// leads to (a merge, or the owner being asked) is recorded there.
func (s *Store) SetBranchCheck(ctx context.Context, id model.DisplayID, branch string, c model.BranchCheck) error {
	sha, err := normalizeHeadSHA(c.SHA)
	if err != nil {
		return err
	}
	if sha == "" {
		return fmt.Errorf("%w: a check needs the branch tip it ran for", ErrInvalid)
	}
	switch c.Outcome {
	case model.CheckPassed, model.CheckSkipped, model.CheckFailed:
	default:
		return fmt.Errorf("%w: unknown check outcome %q", ErrInvalid, c.Outcome)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		res, err := tx.Exec(
			`UPDATE task_branches SET check_sha = ?, check_outcome = ?, check_reason = ?, check_command = ?,
			   check_exit_code = ?, check_log = ?, check_finished_at = ?
			 WHERE task_id = ? AND branch = ?`,
			sha, c.Outcome, c.Reason, c.Command, c.ExitCode, c.LogTail, formatTime(c.FinishedAt), t.ID, branch)
		if err != nil {
			return fmt.Errorf("store branch check: %w", err)
		}
		if n, _ := res.RowsAffected(); n == 0 {
			return fmt.Errorf("%w: branch %s is not recorded on %s", ErrNotFound, branch, t.DisplayID)
		}
		return nil
	})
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
		t, err := mcpWriteTask(ctx, tx, id)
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

// fillBranchBases adds where each branch was cut from. It is best effort like
// the merge state: a store without a Lister, or a git problem, leaves Base nil.
func (s *Store) fillBranchBases(ctx context.Context, projectID string, repo repository, branches []model.TaskBranch) {
	l, ok := repo.git.(gitstate.Lister)
	if !ok || (repo.path == "" && !repo.remote) {
		return
	}
	for i := range branches {
		base := l.Base(ctx, repo.path, branches[i].Branch)
		if base == nil {
			continue
		}
		if !reservedBranches[base.Branch] {
			base.TaskIDs = s.branchTaskIDs(ctx, projectID, base.Branch, branches[i].TaskID)
		}
		branches[i].Base = base
	}
}

// branchTaskIDs lists the tasks of a project that recorded a branch, except one.
func (s *Store) branchTaskIDs(ctx context.Context, projectID, branch, exceptTaskID string) []string {
	ids := []string{}
	_ = s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(
			`SELECT p.prefix || '-' || t.number FROM task_branches b JOIN tasks t ON t.id = b.task_id
			 JOIN projects p ON p.id = t.project_id
			 WHERE t.project_id = ? AND b.branch = ? AND t.id <> ? ORDER BY t.number`, projectID, branch, exceptTaskID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	return ids
}

// Page sizes of ListProjectBranches. Each branch costs a few git commands.
const (
	DefaultBranchPage = 20
	MaxBranchPage     = 100
)

// branchCursor says where a page of ListProjectBranches stopped. Section "g"
// is behind the git branch Name committed at At (unix seconds), section "d"
// behind the recorded-only branch Name ("" is the start of that section).
type branchCursor struct {
	Section string `json:"s"`
	At      int64  `json:"t,omitempty"`
	Name    string `json:"n"`
}

func encodeBranchCursor(c branchCursor) string {
	b, _ := json.Marshal(c)
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeBranchCursor(raw string) (branchCursor, error) {
	if raw == "" {
		return branchCursor{Section: "g"}, nil
	}
	b, err := base64.RawURLEncoding.DecodeString(raw)
	var c branchCursor
	if err != nil || json.Unmarshal(b, &c) != nil || (c.Section != "g" && c.Section != "d") {
		return c, fmt.Errorf("%w: malformed cursor", ErrInvalid)
	}
	return c, nil
}

// ListProjectBranches describes one page of the branches of a project: the
// local branches of its repository, newest first, then recorded branches that
// no longer exist (usually merged and deleted). limit 0 uses
// DefaultBranchPage. Git problems are notes in the result, never errors.
func (s *Store) ListProjectBranches(ctx context.Context, prefix, cursor string, limit int) (*model.ProjectBranches, error) {
	out, err := s.listProjectBranches(ctx, prefix, cursor, limit)
	if err != nil {
		return nil, err
	}
	var projectID string
	if err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err == nil {
			projectID = p.ID
		}
		return err
	}); err != nil {
		return nil, err
	}
	merges := make([]*model.BranchMerge, len(out.Branches))
	for i := range out.Branches {
		merges[i] = &out.Branches[i].Merge
	}
	s.fillMergeReviews(ctx, projectID, merges)
	return out, nil
}

func (s *Store) listProjectBranches(ctx context.Context, prefix, cursor string, limit int) (*model.ProjectBranches, error) {
	if limit == 0 {
		limit = DefaultBranchPage
	}
	if limit < 0 || limit > MaxBranchPage {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalid, MaxBranchPage)
	}
	cur, err := decodeBranchCursor(cursor)
	if err != nil {
		return nil, err
	}
	p, records, order, err := s.projectBranchRecords(ctx, prefix)
	if err != nil {
		return nil, err
	}
	repo, err := s.repositoryOf(ctx, p.ID, p.RepoPath)
	if err != nil {
		return nil, err
	}
	out := &model.ProjectBranches{Branches: []model.ProjectBranch{}, RepoPath: repo.path}
	tasksOf := func(branch string) []model.ProjectBranchTask { return branchTasks(records[branch]) }
	l, ok := repo.git.(gitstate.Lister)
	if !ok {
		out.Error = "branch overview is not available"
		return out, nil
	}
	page := gitstate.ListPage{}
	if cur.Section == "g" {
		page.Limit = limit
		if cur.Name != "" || cur.At != 0 {
			page.After = &gitstate.Position{At: time.Unix(cur.At, 0).UTC(), Name: cur.Name}
		}
	}
	res := l.List(ctx, out.RepoPath, page)
	out.Error = res.Error
	for _, b := range res.Branches {
		at := b.CommittedAt
		pb := model.ProjectBranch{Name: b.Name, Exists: true, Tip: b.Tip, Subject: b.Subject, CommittedAt: &at,
			Base: b.Base, Merge: b.Merge, Worktree: b.Worktree, Tasks: tasksOf(b.Name)}
		if pb.Base != nil && !reservedBranches[pb.Base.Branch] {
			pb.Base.TaskIDs = taskIDsOf(records[pb.Base.Branch])
		}
		out.Branches = append(out.Branches, pb)
	}
	if res.More {
		if n := len(res.Branches); n > 0 {
			last := res.Branches[n-1]
			out.NextCursor = encodeBranchCursor(branchCursor{Section: "g", At: last.CommittedAt.Unix(), Name: last.Name})
		}
		return out, nil
	}
	// Recorded branches whose git branch is gone: judge them by the recorded SHA.
	// Only when the listing worked, so a broken repository is not buried in rows.
	if res.Error != "" {
		return out, nil
	}
	var gone []string
	for _, name := range order {
		if !res.Names[name] {
			gone = append(gone, name)
		}
	}
	if cur.Section == "d" && cur.Name != "" {
		// A record removed since the last page leaves nothing to continue from.
		pos := slices.Index(order, cur.Name)
		gone = slices.DeleteFunc(gone, func(n string) bool { return pos < 0 || slices.Index(order, n) <= pos })
	}
	take := gone
	if room := limit - len(out.Branches); len(take) > room {
		take = take[:room]
	}
	merges := evaluateAll(ctx, repo, len(take), func(i int) (string, string) {
		return take[i], recordedHead(records[take[i]])
	})
	for i, name := range take {
		m := merges[i]
		out.Branches = append(out.Branches, model.ProjectBranch{Name: name, Tip: m.Tip, Merge: m,
			Tasks: tasksOf(name)})
	}
	if len(gone) > len(take) {
		last := ""
		if n := len(take); n > 0 {
			last = take[n-1]
		}
		out.NextCursor = encodeBranchCursor(branchCursor{Section: "d", Name: last})
	}
	return out, nil
}

// projectBranchRecords reads the project and its recorded branches, grouped
// by name. order lists the names in the order they were first recorded.
func (s *Store) projectBranchRecords(ctx context.Context, prefix string) (*model.Project, map[string][]recordedBranch, []string, error) {
	var p *model.Project
	records := map[string][]recordedBranch{}
	var order []string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		if p, err = projectByPrefix(tx, prefix); err != nil {
			return err
		}
		rows, err := tx.Query(
			`SELECT b.id, b.branch, b.head_sha, b.merge_commit, p.prefix || '-' || t.number, t.title
			 FROM task_branches b JOIN tasks t ON t.id = b.task_id
			 JOIN projects p ON p.id = t.project_id
			 WHERE t.project_id = ? ORDER BY b.created_at, b.id`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var r recordedBranch
			if err := rows.Scan(&r.recordID, &r.branch, &r.headSHA, &r.mergeCommit, &r.displayID, &r.title); err != nil {
				return err
			}
			if _, seen := records[r.branch]; !seen {
				order = append(order, r.branch)
			}
			records[r.branch] = append(records[r.branch], r)
		}
		return rows.Err()
	})
	return p, records, order, err
}

func branchTasks(rs []recordedBranch) []model.ProjectBranchTask {
	ts := []model.ProjectBranchTask{}
	for _, r := range rs {
		ts = append(ts, model.ProjectBranchTask{DisplayID: r.displayID, Title: r.title, RecordID: r.recordID})
	}
	return ts
}

// recordedHead is the last head SHA recorded for a branch, "" when none was.
func recordedHead(rs []recordedBranch) string {
	sha := ""
	for _, r := range rs {
		if r.headSHA != "" {
			sha = r.headSHA
		}
	}
	return sha
}

type recordedBranch struct {
	recordID, branch, headSHA, mergeCommit, displayID, title string
}

func taskIDsOf(rs []recordedBranch) []string {
	ids := []string{}
	for _, r := range rs {
		ids = append(ids, r.displayID)
	}
	return ids
}
