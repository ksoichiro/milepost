package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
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
	c.Images = []model.Image{}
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
	if err := rows.Err(); err != nil {
		return nil, err
	}
	_, byComment, err := loadTaskImages(tx, taskID)
	if err != nil {
		return nil, err
	}
	for i := range out {
		if imgs, ok := byComment[out[i].ID]; ok {
			out[i].Images = imgs
		}
	}
	return out, nil
}

func commentByID(tx *sql.Tx, id string) (*model.Comment, error) {
	c, err := scanComment(tx.QueryRow(commentSelect+` WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "comment "+id)
	}
	if c.Images, err = partImages(tx, c.TaskID, c.ID); err != nil {
		return nil, err
	}
	return c, nil
}

// requireCommentBody rejects a blank body unless the comment has an image.
func requireCommentBody(body string, images int) error {
	if strings.TrimSpace(body) == "" && images == 0 {
		return fmt.Errorf("%w: comment body is required", ErrInvalid)
	}
	return nil
}

// insertComment inserts a comment, refreshes the search index, and records the
// comment activity and comment.added event. It returns the new comment ID.
func insertComment(tx *sql.Tx, t *model.Task, actor, body string, imageIDs []string) (string, error) {
	cid, now := ulid.Make().String(), nowString()
	if _, err := tx.Exec(
		`INSERT INTO comments (id, task_id, body, actor, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?)`,
		cid, t.ID, body, actor, now, now); err != nil {
		return "", fmt.Errorf("insert comment: %w", err)
	}
	if _, err := setImages(tx, t.ID, cid, imageIDs); err != nil {
		return "", err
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
	if err := requireCommentBody(in.Body, len(in.ImageIDs)); err != nil {
		return nil, err
	}
	var out *model.Comment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		cid, err := insertComment(tx, t, actor, in.Body, in.ImageIDs)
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

// requireEditableComment loads a comment and checks that actor may change it.
// Only the author may edit or delete a comment. A comment that holds a refine
// result is also off limits: the web UI draws it as a proposal card from the
// refinement, so a changed body would disagree with the card.
func requireEditableComment(tx *sql.Tx, actor, commentID string) (*model.Comment, error) {
	c, err := commentByID(tx, commentID)
	if err != nil {
		return nil, err
	}
	if c.Actor != actor {
		return nil, fmt.Errorf("%w: comment %s was written by %s", ErrForbidden, commentID, c.Actor)
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM refinements WHERE comment_id = ?`, commentID).Scan(&n); err != nil {
		return nil, err
	}
	if n > 0 {
		return nil, fmt.Errorf("%w: comment %s holds a refine result", ErrInvalid, commentID)
	}
	return c, nil
}

// UpdateComment rewrites a comment body. Only the author may do it. It is a
// correction of the log, so no activity or event is recorded.
func (s *Store) UpdateComment(ctx context.Context, actor, commentID, body string) (*model.Comment, error) {
	return s.EditComment(ctx, actor, commentID, model.UpdateCommentInput{Body: body})
}

// EditComment rewrites a comment body and, when in.ImageIDs is set, replaces
// its images. The same rules as UpdateComment apply.
func (s *Store) EditComment(ctx context.Context, actor, commentID string, in model.UpdateCommentInput) (*model.Comment, error) {
	var out *model.Comment
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if err := mcpCheckComment(ctx, tx, commentID); err != nil {
			return err
		}
		c, err := requireEditableComment(tx, actor, commentID)
		if err != nil {
			return err
		}
		n := len(c.Images)
		if in.ImageIDs != nil {
			n = len(*in.ImageIDs)
		}
		if err := requireCommentBody(in.Body, n); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE comments SET body = ?, updated_at = ? WHERE id = ?`, in.Body, nowString(), commentID); err != nil {
			return fmt.Errorf("update comment: %w", err)
		}
		if in.ImageIDs != nil {
			if _, err := setImages(tx, c.TaskID, commentID, *in.ImageIDs); err != nil {
				return err
			}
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

// DeleteComment removes a comment row. Only the author may do it.
func (s *Store) DeleteComment(ctx context.Context, actor, commentID string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		c, err := requireEditableComment(tx, actor, commentID)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM comments WHERE id = ?`, commentID); err != nil {
			return fmt.Errorf("delete comment: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM task_images WHERE task_id = ? AND comment_id = ?`, c.TaskID, commentID); err != nil {
			return fmt.Errorf("delete comment images: %w", err)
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
