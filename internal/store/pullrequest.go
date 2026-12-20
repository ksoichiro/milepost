package store

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// NormalizePRURL reduces a pull request URL to scheme://host/<path>/pull/<n>
// so that /files, trailing slashes, queries and fragments do not create
// duplicates. The host is lowercased because DNS names are case-insensitive,
// while the path is left alone. Only the "pull" segment followed by digits is recognized.
func NormalizePRURL(raw string) (string, int64, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", 0, fmt.Errorf("%w: pull request URL must be http(s): %q", ErrInvalid, raw)
	}
	segs := strings.Split(strings.Trim(u.Path, "/"), "/")
	for i := 1; i < len(segs)-1; i++ {
		if segs[i] != "pull" {
			continue
		}
		n, err := strconv.ParseInt(segs[i+1], 10, 64)
		if err != nil || n <= 0 {
			break
		}
		return u.Scheme + "://" + strings.ToLower(u.Host) + "/" + strings.Join(segs[:i+2], "/"), n, nil
	}
	return "", 0, fmt.Errorf("%w: not a pull request URL (expected .../pull/<number>): %q", ErrInvalid, raw)
}

// loadPullRequests returns the pull requests of a task, oldest first.
func loadPullRequests(tx *sql.Tx, taskID string) ([]model.PullRequest, error) {
	rows, err := tx.Query(
		`SELECT `+prStatusCols+`
		 FROM pull_requests WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.PullRequest{}
	for rows.Next() {
		p, err := scanPullRequestStatus(rows, time.Now())
		if err != nil {
			return nil, err
		}
		out = append(out, *p)
	}
	return out, rows.Err()
}

// LinkPullRequest records a pull request on a task. Recording the same URL
// again only fills in a branch or agent ID, so it writes no activity or event
// and an agent can repeat the call safely.
func (s *Store) LinkPullRequest(ctx context.Context, actor string, id model.DisplayID, in model.LinkPullRequestInput) (bool, error) {
	u, number, err := NormalizePRURL(in.URL)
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
		if err := tx.QueryRow(`SELECT COUNT(*) FROM pull_requests WHERE task_id = ? AND url = ?`, t.ID, u).Scan(&n); err != nil {
			return err
		}
		created = n == 0
		now := nowString()
		minutes, err := prWatchMinutesTx(tx)
		if err != nil {
			return err
		}
		var watchUntil any // NULL when watching is off
		if minutes > 0 {
			watchUntil = formatTime(time.Now().Add(time.Duration(minutes) * time.Minute))
		}
		if _, err := tx.Exec(
			`INSERT INTO pull_requests (id, task_id, url, number, branch, agent_id, actor, created_at, updated_at, watch_until)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			 ON CONFLICT (task_id, url) DO UPDATE SET
			   branch = CASE WHEN excluded.branch <> '' THEN excluded.branch ELSE pull_requests.branch END,
			   agent_id = CASE WHEN excluded.agent_id <> '' THEN excluded.agent_id ELSE pull_requests.agent_id END,
			   updated_at = excluded.updated_at,
			   watch_until = excluded.watch_until`,
			ulid.Make().String(), t.ID, u, number, in.Branch, in.AgentID, actor, now, now, watchUntil); err != nil {
			return fmt.Errorf("insert pull request: %w", err)
		}
		if !created {
			return nil
		}
		if err := appendActivity(tx, t.ID, actor, "pull_request", nil, &u); err != nil {
			return err
		}
		return appendEvent(tx, actor, "pull_request.added", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "url": u, "number": number})
	})
	if err != nil {
		return false, err
	}
	return created, nil
}

// UnlinkPullRequest removes a pull request from a task.
func (s *Store) UnlinkPullRequest(ctx context.Context, actor string, id model.DisplayID, prID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		var u string
		var number int64
		if err := tx.QueryRow(`SELECT url, number FROM pull_requests WHERE id = ? AND task_id = ?`, prID, t.ID).Scan(&u, &number); err != nil {
			return notFoundIfNoRows(err, "pull request "+prID)
		}
		if _, err := tx.Exec(`DELETE FROM pull_requests WHERE id = ? AND task_id = ?`, prID, t.ID); err != nil {
			return fmt.Errorf("delete pull request: %w", err)
		}
		if err := appendActivity(tx, t.ID, actor, "pull_request", &u, nil); err != nil {
			return err
		}
		return appendEvent(tx, actor, "pull_request.removed", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "url": u, "number": number})
	})
}
