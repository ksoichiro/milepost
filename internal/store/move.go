package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/rank"
)

// moveTarget is a validated MoveInput: either an anchor with a side, or an end.
type moveTarget struct {
	anchor string // display ID (tasks) or ID (milestones); empty for ends
	side   string // "after", "before", "top" or "bottom"
}

// parseMove checks that exactly one of After, Before and Position is set.
func parseMove(in model.MoveInput) (moveTarget, error) {
	n := 0
	var t moveTarget
	if in.After != nil {
		n++
		t = moveTarget{anchor: *in.After, side: "after"}
	}
	if in.Before != nil {
		n++
		t = moveTarget{anchor: *in.Before, side: "before"}
	}
	if in.Position != nil {
		n++
		switch *in.Position {
		case "top", "bottom":
			t = moveTarget{side: *in.Position}
		default:
			return t, fmt.Errorf("%w: position must be \"top\" or \"bottom\"", ErrInvalid)
		}
	}
	if n != 1 {
		return t, fmt.Errorf("%w: exactly one of after, before and position is required", ErrInvalid)
	}
	if t.anchor == "" && (t.side == "after" || t.side == "before") {
		return t, fmt.Errorf("%w: %s anchor is empty", ErrInvalid, t.side)
	}
	return t, nil
}

// rankBetweenNeighbours computes the rank that places a row of table next to
// anchorID (side "after" or "before") or at an end (side "top" or "bottom",
// anchorID ignored). Neighbours are looked up in the whole project order and
// movingID is skipped, so a row moved next to its current neighbour still gets
// a rank strictly between the two remaining rows. table is a package constant,
// never caller input.
func rankBetweenNeighbours(tx *sql.Tx, table, projectID, movingID, anchorID, side string) (string, error) {
	var prev, next string
	switch side {
	case "top", "bottom":
		agg := "MIN"
		if side == "bottom" {
			agg = "MAX"
		}
		var edge sql.NullString
		if err := tx.QueryRow(`SELECT `+agg+`(rank) FROM `+table+` WHERE project_id = ? AND id <> ?`,
			projectID, movingID).Scan(&edge); err != nil {
			return "", err
		}
		if side == "top" {
			next = edge.String
		} else {
			prev = edge.String
		}
	case "after", "before":
		var anchor string
		if err := tx.QueryRow(`SELECT rank FROM `+table+` WHERE id = ? AND project_id = ?`,
			anchorID, projectID).Scan(&anchor); err != nil {
			return "", invalidIfNoRows(err, "anchor "+anchorID+" not found in this project")
		}
		var other sql.NullString
		var q string
		if side == "after" {
			q = `SELECT rank FROM ` + table + ` WHERE project_id = ? AND id <> ? AND rank > ? ORDER BY rank LIMIT 1`
		} else {
			q = `SELECT rank FROM ` + table + ` WHERE project_id = ? AND id <> ? AND rank < ? ORDER BY rank DESC LIMIT 1`
		}
		if err := tx.QueryRow(q, projectID, movingID, anchor).Scan(&other); err != nil && !errors.Is(err, sql.ErrNoRows) {
			return "", err
		}
		if side == "after" {
			prev, next = anchor, other.String
		} else {
			prev, next = other.String, anchor
		}
	default:
		return "", fmt.Errorf("%w: unknown move side %q", ErrInvalid, side)
	}
	if prev == "" && next == "" {
		return rank.Initial(), nil
	}
	return rank.Between(prev, next)
}

// MoveTask repositions a task in its project's task order. After and Before
// take display IDs of tasks in the same project.
func (s *Store) MoveTask(ctx context.Context, actor string, id model.DisplayID, in model.MoveInput) (*model.Task, error) {
	target, err := parseMove(in)
	if err != nil {
		return nil, err
	}
	var out *model.Task
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		anchorID := ""
		if target.anchor != "" {
			aid, err := model.ParseDisplayID(target.anchor)
			if err != nil {
				return fmt.Errorf("%w: %v", ErrInvalid, err)
			}
			a, err := taskByDisplayID(tx, aid)
			if err != nil {
				return invalidIfNotFound(err)
			}
			if a.ProjectID != t.ProjectID {
				return fmt.Errorf("%w: %s is in a different project", ErrInvalid, a.DisplayID)
			}
			if a.ID == t.ID {
				return fmt.Errorf("%w: cannot move %s relative to itself", ErrInvalid, t.DisplayID)
			}
			anchorID = a.ID
		}
		r, err := rankBetweenNeighbours(tx, "tasks", t.ProjectID, t.ID, anchorID, target.side)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE tasks SET rank = ?, updated_at = ? WHERE id = ?`, r, nowString(), t.ID); err != nil {
			return fmt.Errorf("move task: %w", err)
		}
		if err := appendEvent(tx, "task.moved", t.ProjectID, &t.ID,
			map[string]any{"display_id": t.DisplayID, "actor": actor}); err != nil {
			return err
		}
		out, err = taskByID(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
