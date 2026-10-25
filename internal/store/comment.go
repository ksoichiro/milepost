package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/fuda/internal/model"
)

const commentSelect = `SELECT id, task_id, body, actor, created_at, updated_at FROM comments`

func scanComment(r rowScanner) (*model.Comment, error) {
	var c model.Comment
	var created, updated string
	if err := r.Scan(&c.ID, &c.TaskID, &c.Body, &c.Actor, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if c.CreatedAt, c.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &c, nil
}

// loadComments returns the comments of a task, oldest first.
func loadComments(tx *sql.Tx, taskID string) ([]model.Comment, error) {
	rows, err := tx.Query(commentSelect+` WHERE task_id = ? ORDER BY created_at, id`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.Comment{}
	for rows.Next() {
		c, err := scanComment(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *c)
	}
	return out, rows.Err()
}

func commentByID(tx *sql.Tx, id string) (*model.Comment, error) {
	c, err := scanComment(tx.QueryRow(commentSelect+` WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "comment "+id)
	}
	return c, nil
}

func requireCommentBody(body string) error {
	if strings.TrimSpace(body) == "" {
		return fmt.Errorf("%w: comment body is required", ErrInvalid)
	}
	return nil
}

// insertComment inserts a comment, refreshes the search index, and records the
// comment activity and comment.added event. It returns the new comment ID.
func insertComment(tx *sql.Tx, t *model.Task, actor, body string) (string, error) {
	cid, now := ulid.Make().String(), nowString()
	if _, err := tx.Exec(
		`INSERT INTO comments (id, task_id, body, actor, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		cid, t.ID, body, actor, now, now); err != nil {
		return "", fmt.Errorf("insert comment: %w", err)
	}
	if err := upsertFTS(tx, t.ID); err != nil {
		return "", err
	}
	if err := appendActivity(tx, t.ID, actor, "comment", nil, &cid); err != nil {
		return "", err
	}
	if err := appendEvent(tx, actor, "comment.added", t.ProjectID, &t.ID,
		map[string]any{"display_id": t.DisplayID, "comment_id": cid}); err != nil {
		return "", err
	}
	return cid, nil
}

// AddComment appends a comment to a task, records activity and emits comment.added.
func (s *Store) AddComment(ctx context.Context, actor string, id model.DisplayID, in model.CreateCommentInput) (*model.Comment, error) {
	if err := requireCommentBody(in.Body); err != nil {
		return nil, err
	}
	var out *model.Comment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		cid, err := insertComment(tx, t, actor, in.Body)
		if err != nil {
			return err
		}
		out, err = commentByID(tx, cid)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateComment rewrites a comment body. It is a correction of the log, so no
// activity or event is recorded.
func (s *Store) UpdateComment(ctx context.Context, actor, commentID, body string) (*model.Comment, error) {
	if err := requireCommentBody(body); err != nil {
		return nil, err
	}
	var out *model.Comment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		res, err := tx.Exec(`UPDATE comments SET body = ?, updated_at = ? WHERE id = ?`, body, nowString(), commentID)
		if err != nil {
			return fmt.Errorf("update comment: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: comment %s", ErrNotFound, commentID)
		}
		if out, err = commentByID(tx, commentID); err != nil {
			return err
		}
		return upsertFTS(tx, out.TaskID)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteComment removes a comment row.
func (s *Store) DeleteComment(ctx context.Context, actor, commentID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		c, err := commentByID(tx, commentID)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM comments WHERE id = ?`, commentID)
		if err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: comment %s", ErrNotFound, commentID)
		}
		return upsertFTS(tx, c.TaskID)
	})
}

// ListComments returns the comments of a task, oldest first.
func (s *Store) ListComments(ctx context.Context, id model.DisplayID) ([]model.Comment, error) {
	var out []model.Comment
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		out, err = loadComments(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
