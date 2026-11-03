package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/fuda/internal/model"
)

const relationRelated = "related"

// loadRelated returns the tasks linked to taskID, ordered by display ID.
func loadRelated(tx *sql.Tx, taskID string) ([]model.RelatedTask, error) {
	rows, err := tx.Query(
		`SELECT p.prefix, o.number, o.title, r.kind FROM relations r
		 JOIN tasks o ON o.id = CASE WHEN r.task_a_id = ?1 THEN r.task_b_id ELSE r.task_a_id END
		 JOIN projects p ON p.id = o.project_id
		 WHERE r.task_a_id = ?1 OR r.task_b_id = ?1
		 ORDER BY p.prefix, o.number, r.kind`, taskID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := []model.RelatedTask{}
	for rows.Next() {
		var prefix, title, kind string
		var number int64
		if err := rows.Scan(&prefix, &number, &title, &kind); err != nil {
			return nil, err
		}
		out = append(out, model.RelatedTask{DisplayID: model.DisplayID{Prefix: prefix, Number: number}.String(), Title: title, Kind: kind})
	}
	return out, rows.Err()
}

// relationTasks resolves both ends of a link request and returns them with the
// smaller ULID first, as the relations table requires.
func relationTasks(tx *sql.Tx, a, b model.DisplayID, kind string) (lo, hi *model.Task, err error) {
	if kind != relationRelated {
		return nil, nil, fmt.Errorf("%w: unsupported relation kind %q", ErrInvalid, kind)
	}
	if a == b {
		return nil, nil, fmt.Errorf("%w: cannot relate %s to itself", ErrInvalid, a)
	}
	ta, err := taskByDisplayID(tx, a)
	if err != nil {
		return nil, nil, err
	}
	tb, err := taskByDisplayID(tx, b)
	if err != nil {
		return nil, nil, err
	}
	if ta.ID > tb.ID {
		ta, tb = tb, ta
	}
	return ta, tb, nil
}

// recordRelationChange writes the activity rows (one per task) and the event.
func recordRelationChange(tx *sql.Tx, actor, eventType string, x, y *model.Task, added bool) error {
	for _, p := range [][2]*model.Task{{x, y}, {y, x}} {
		self, other := p[0], p[1]
		var oldV, newV *string
		if added {
			newV = &other.DisplayID
		} else {
			oldV = &other.DisplayID
		}
		if err := appendActivity(tx, self.ID, actor, "relation", oldV, newV); err != nil {
			return err
		}
	}
	return appendEvent(tx, actor, eventType, x.ProjectID, &x.ID,
		map[string]any{"display_id": x.DisplayID, "other_display_id": y.DisplayID, "kind": relationRelated})
}

// linkNewTask relates the task just inserted to the tasks named in
// in.RelatedTo, inside the creating transaction. Without RelatedTo, the task of
// the caller's agent session (in.AgentID) is used when it is in the same
// project, so an agent that forgets related_to still leaves a trail. An unknown
// or foreign session is skipped, never an error: the ID comes from the caller's
// environment, not from what the caller asked for.
func linkNewTask(tx *sql.Tx, actor string, p *model.Project, id string, in model.CreateTaskInput) error {
	var others []*model.Task
	for _, raw := range in.RelatedTo {
		did, err := model.ParseDisplayID(raw)
		if err != nil {
			return fmt.Errorf("%w: related_to: %v", ErrInvalid, err)
		}
		if did.Prefix != p.Prefix {
			return fmt.Errorf("%w: related_to %s belongs to another project", ErrInvalid, did)
		}
		o, err := taskByDisplayID(tx, did)
		if err != nil {
			return invalidIfNotFound(err)
		}
		others = append(others, o)
	}
	if len(in.RelatedTo) == 0 && in.AgentID != "" {
		var taskID sql.NullString
		err := tx.QueryRow(`SELECT task_id FROM agent_sessions WHERE id = ?`, in.AgentID).Scan(&taskID)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("look up agent session: %w", err)
		}
		if taskID.Valid {
			o, err := taskByID(tx, taskID.String)
			if err != nil {
				return err
			}
			if o.ProjectID == p.ID {
				others = append(others, o)
			}
		}
	}
	if len(others) == 0 {
		return nil
	}
	self, err := taskByID(tx, id)
	if err != nil {
		return err
	}
	for _, o := range others {
		lo, hi := self, o
		if lo.ID > hi.ID {
			lo, hi = hi, lo
		}
		res, err := tx.Exec(
			`INSERT INTO relations (task_a_id, task_b_id, kind, created_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT (task_a_id, task_b_id, kind) DO NOTHING`, lo.ID, hi.ID, relationRelated, nowString())
		if err != nil {
			return fmt.Errorf("insert relation: %w", err)
		}
		// A repeated ID in related_to is a no-op, like LinkTasks.
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			continue
		}
		if err := recordRelationChange(tx, actor, "relation.added", lo, hi, true); err != nil {
			return err
		}
	}
	return nil
}

// LinkTasks links two tasks. Linking an existing pair again is a no-op.
func (s *Store) LinkTasks(ctx context.Context, actor string, a, b model.DisplayID, kind string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		lo, hi, err := relationTasks(tx, a, b, kind)
		if err != nil {
			return err
		}
		res, err := tx.Exec(
			`INSERT INTO relations (task_a_id, task_b_id, kind, created_at) VALUES (?, ?, ?, ?)
			 ON CONFLICT (task_a_id, task_b_id, kind) DO NOTHING`, lo.ID, hi.ID, kind, nowString())
		if err != nil {
			return fmt.Errorf("insert relation: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return nil
		}
		return recordRelationChange(tx, actor, "relation.added", lo, hi, true)
	})
}

// UnlinkTasks removes a link. A missing link is ErrNotFound.
func (s *Store) UnlinkTasks(ctx context.Context, actor string, a, b model.DisplayID, kind string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		lo, hi, err := relationTasks(tx, a, b, kind)
		if err != nil {
			return err
		}
		res, err := tx.Exec(`DELETE FROM relations WHERE task_a_id = ? AND task_b_id = ? AND kind = ?`, lo.ID, hi.ID, kind)
		if err != nil {
			return fmt.Errorf("delete relation: %w", err)
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return fmt.Errorf("%w: no %s relation between %s and %s", ErrNotFound, kind, a, b)
		}
		return recordRelationChange(tx, actor, "relation.removed", lo, hi, false)
	})
}

// ListRelated returns the tasks linked to a task, ordered by display ID.
func (s *Store) ListRelated(ctx context.Context, id model.DisplayID) ([]model.RelatedTask, error) {
	var out []model.RelatedTask
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		out, err = loadRelated(tx, t.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
