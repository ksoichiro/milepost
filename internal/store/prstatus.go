package store

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/ksoichiro/fuda/internal/model"
)

const prStatusCols = `id, task_id, url, number, branch, agent_id, actor, created_at, updated_at,
	state, is_draft, checks, mergeable, checked_at, watch_until`

// scanPullRequestStatus reads a row selected with prStatusCols. Watching is
// derived against now so callers never see a stale flag.
func scanPullRequestStatus(r rowScanner, now time.Time) (*model.PullRequest, error) {
	var p model.PullRequest
	var created, updated string
	var draft sql.NullInt64
	var checkedAt, watchUntil sql.NullString
	if err := r.Scan(&p.ID, &p.TaskID, &p.URL, &p.Number, &p.Branch, &p.AgentID, &p.Actor, &created, &updated,
		&p.State, &draft, &p.Checks, &p.Mergeable, &checkedAt, &watchUntil); err != nil {
		return nil, err
	}
	var err error
	if p.CreatedAt, p.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	p.IsDraft = draft.Int64 != 0
	if checkedAt.Valid {
		t, err := parseTime(checkedAt.String)
		if err != nil {
			return nil, err
		}
		p.CheckedAt = &t
	}
	if watchUntil.Valid {
		t, err := parseTime(watchUntil.String)
		if err != nil {
			return nil, err
		}
		p.WatchUntil = &t
		p.Watching = t.After(now)
	}
	return &p, nil
}

// ListWatchedPullRequests returns the pull requests whose watch has not
// ended at now, oldest first.
func (s *Store) ListWatchedPullRequests(ctx context.Context, now time.Time) ([]model.PullRequest, error) {
	out := []model.PullRequest{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT `+prStatusCols+` FROM pull_requests
			WHERE watch_until > ? ORDER BY created_at, id`, formatTime(now))
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			p, err := scanPullRequestStatus(rows, now)
			if err != nil {
				return err
			}
			out = append(out, *p)
		}
		return rows.Err()
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetPullRequest returns one pull request by its ID.
func (s *Store) GetPullRequest(ctx context.Context, prID string) (*model.PullRequest, error) {
	var p *model.PullRequest
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		p, err = scanPullRequestStatus(tx.QueryRow(`SELECT `+prStatusCols+` FROM pull_requests WHERE id = ?`, prID), time.Now())
		return notFoundIfNoRows(err, "pull request "+prID)
	})
	if err != nil {
		return nil, err
	}
	return p, nil
}

// RecordPullRequestCheck stores a status reading. It deliberately leaves
// updated_at alone and writes no activity or event: status polling is not an
// edit, and it would otherwise flood the feed. A merged or closed pull
// request is final, so its watch ends. A deleted row is not an error because
// the pull request may be unlinked while a check is in flight.
func (s *Store) RecordPullRequestCheck(ctx context.Context, prID string, c model.PRCheck, at time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		draft := 0
		if c.IsDraft {
			draft = 1
		}
		_, err := tx.Exec(`UPDATE pull_requests SET state = ?, is_draft = ?, checks = ?, mergeable = ?, checked_at = ?,
			watch_until = CASE WHEN ? IN (?, ?) THEN NULL ELSE watch_until END
			WHERE id = ?`,
			c.State, draft, c.Checks, c.Mergeable, formatTime(at),
			c.State, model.PRStateMerged, model.PRStateClosed, prID)
		return err
	})
}

// StopPullRequestWatch ends the watch of a pull request.
func (s *Store) StopPullRequestWatch(ctx context.Context, prID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE pull_requests SET watch_until = NULL WHERE id = ?`, prID)
		return err
	})
}

// loadPRBadges returns the pull requests of the given tasks by task ID,
// oldest first, in one query so a list page costs one round trip.
func loadPRBadges(tx *sql.Tx, taskIDs []string) (map[string][]model.PRBadge, error) {
	out := map[string][]model.PRBadge{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	now := time.Now()
	rows, err := tx.Query(`SELECT task_id, number, url, state, is_draft, checks, mergeable, checked_at, watch_until
		FROM pull_requests WHERE task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")+`)
		ORDER BY created_at, id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID string
		var b model.PRBadge
		var draft sql.NullInt64
		var checkedAt, watchUntil sql.NullString
		if err := rows.Scan(&taskID, &b.Number, &b.URL, &b.State, &draft, &b.Checks, &b.Mergeable, &checkedAt, &watchUntil); err != nil {
			return nil, err
		}
		b.IsDraft = draft.Int64 != 0
		if checkedAt.Valid {
			t, err := parseTime(checkedAt.String)
			if err != nil {
				return nil, err
			}
			b.CheckedAt = &t
		}
		if watchUntil.Valid {
			t, err := parseTime(watchUntil.String)
			if err != nil {
				return nil, err
			}
			b.Watching = t.After(now)
		}
		out[taskID] = append(out[taskID], b)
	}
	return out, rows.Err()
}
