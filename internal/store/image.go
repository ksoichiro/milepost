package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/ksoichiro/milepost/internal/agent/images"
	"github.com/ksoichiro/milepost/internal/model"
)

// MaxPartImages is how many images the description or one comment may carry.
const MaxPartImages = 10

// cleanImageIDs checks ids against the image id pattern and drops repeats,
// keeping the first position. Whether the files exist is the server's check:
// the store never touches the file system.
func cleanImageIDs(ids []string) ([]string, error) {
	out := make([]string, 0, len(ids))
	seen := map[string]bool{}
	for _, id := range ids {
		if images.MediaType(id) == "" {
			return nil, fmt.Errorf("%w: invalid image id %q", ErrInvalid, id)
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) > MaxPartImages {
		return nil, fmt.Errorf("%w: at most %d images per description or comment", ErrInvalid, MaxPartImages)
	}
	return out, nil
}

func newImage(id string) model.Image {
	return model.Image{ID: id, MediaType: images.MediaType(id)}
}

// partImages returns the images of one part (commentID "" is the description).
func partImages(tx *sql.Tx, taskID, commentID string) ([]model.Image, error) {
	rows, err := tx.Query(`SELECT image_id FROM task_images WHERE task_id = ? AND comment_id = ? ORDER BY position`, taskID, commentID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.Image{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, newImage(id))
	}
	return out, rows.Err()
}

// loadTaskImages returns the description images of a task and the images of
// each of its comments by comment ID.
func loadTaskImages(tx *sql.Tx, taskID string) ([]model.Image, map[string][]model.Image, error) {
	rows, err := tx.Query(`SELECT comment_id, image_id FROM task_images WHERE task_id = ? ORDER BY position`, taskID)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	desc := []model.Image{}
	byComment := map[string][]model.Image{}
	for rows.Next() {
		var cid, id string
		if err := rows.Scan(&cid, &id); err != nil {
			return nil, nil, err
		}
		if cid == "" {
			desc = append(desc, newImage(id))
		} else {
			byComment[cid] = append(byComment[cid], newImage(id))
		}
	}
	return desc, byComment, rows.Err()
}

// setImages makes ids the images of the part, in order, and reports whether
// that changed anything.
func setImages(tx *sql.Tx, taskID, commentID string, ids []string) (bool, error) {
	ids, err := cleanImageIDs(ids)
	if err != nil {
		return false, err
	}
	cur, err := partImages(tx, taskID, commentID)
	if err != nil {
		return false, err
	}
	same := len(cur) == len(ids)
	for i := 0; same && i < len(ids); i++ {
		same = cur[i].ID == ids[i]
	}
	if same {
		return false, nil
	}
	if _, err := tx.Exec(`DELETE FROM task_images WHERE task_id = ? AND comment_id = ?`, taskID, commentID); err != nil {
		return false, fmt.Errorf("clear images: %w", err)
	}
	for i, id := range ids {
		if _, err := tx.Exec(`INSERT INTO task_images (task_id, comment_id, image_id, position) VALUES (?, ?, ?, ?)`,
			taskID, commentID, id, i); err != nil {
			return false, fmt.Errorf("insert image: %w", err)
		}
	}
	return true, nil
}

// TaskIDOf returns the internal ID (ULID) of the task, which names its image
// directory.
func (s *Store) TaskIDOf(ctx context.Context, id model.DisplayID) (string, error) {
	var out string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		out = t.ID
		return nil
	})
	return out, err
}

// ReferencedImageIDs returns the ids of every image a part of the task owns.
func (s *Store) ReferencedImageIDs(ctx context.Context, taskID string) (map[string]bool, error) {
	out := map[string]bool{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT image_id FROM task_images WHERE task_id = ?`, taskID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out[id] = true
		}
		return rows.Err()
	})
	return out, err
}

// TaskIDOfComment returns the internal ID (ULID) of the task a comment is on.
func (s *Store) TaskIDOfComment(ctx context.Context, commentID string) (string, error) {
	var out string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		c, err := commentByID(tx, commentID)
		if err != nil {
			return err
		}
		out = c.TaskID
		return nil
	})
	return out, err
}

// CommentImageIDs returns the ids of the images a comment owns.
func (s *Store) CommentImageIDs(ctx context.Context, commentID string) ([]string, error) {
	var out []string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT image_id FROM task_images WHERE comment_id = ? ORDER BY position`, commentID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			out = append(out, id)
		}
		return rows.Err()
	})
	return out, err
}
