package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/fuda/internal/model"
)

const (
	relationRelated = "related"
	// relationBlocks is directed: task_a_id is the prerequisite, task_b_id the
	// dependent task.
	relationBlocks = "blocks"
	// relationBlockedBy is only an input alias of blocks seen from the
	// dependent task; it is never stored.
	relationBlockedBy = "blocked_by"
	// relationDuplicates is directed: task_a_id is the duplicate and task_b_id
	// the original it repeats. Nothing happens to the duplicate's status, the
	// owner decides whether to cancel it.
	relationDuplicates = "duplicates"
	// relationDuplicatedBy is only an input alias of duplicates seen from the
	// original task; it is never stored.
	relationDuplicatedBy = "duplicated_by"
)

// loadRelated returns the tasks linked to taskID, ordered by display ID.
func loadRelated(tx *sql.Tx, taskID string) ([]model.RelatedTask, error) {
	rows, err := tx.Query(
		`SELECT p.prefix, o.number, o.title,
		   CASE WHEN r.kind = 'blocks' AND r.task_b_id = ?1 THEN 'blocked_by'
		        WHEN r.kind = 'duplicates' AND r.task_b_id = ?1 THEN 'duplicated_by'
		        ELSE r.kind END AS k
		 FROM relations r
		 JOIN tasks o ON o.id = CASE WHEN r.task_a_id = ?1 THEN r.task_b_id ELSE r.task_a_id END
		 JOIN projects p ON p.id = o.project_id
		 WHERE r.task_a_id = ?1 OR r.task_b_id = ?1
		 ORDER BY p.prefix, o.number, k`, taskID)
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

// relationTasks resolves both ends of a link request and returns them in the
// order the relations table stores them, with the stored kind. For related
// the smaller ULID comes first. For blocks the prerequisite comes first, and
// blocked_by (the same link seen from the dependent task) is turned around.
// Likewise duplicates puts the duplicate first and duplicated_by is turned around.
func relationTasks(tx *sql.Tx, a, b model.DisplayID, kind string) (first, second *model.Task, stored string, err error) {
	switch kind {
	case relationRelated, relationBlocks, relationBlockedBy, relationDuplicates, relationDuplicatedBy:
	default:
		return nil, nil, "", fmt.Errorf("%w: unsupported relation kind %q", ErrInvalid, kind)
	}
	if a == b {
		return nil, nil, "", fmt.Errorf("%w: cannot relate %s to itself", ErrInvalid, a)
	}
	ta, err := taskByDisplayID(tx, a)
	if err != nil {
		return nil, nil, "", err
	}
	tb, err := taskByDisplayID(tx, b)
	if err != nil {
		return nil, nil, "", err
	}
	switch kind {
	case relationBlocks:
		return ta, tb, relationBlocks, nil
	case relationBlockedBy:
		return tb, ta, relationBlocks, nil
	case relationDuplicates:
		return ta, tb, relationDuplicates, nil
	case relationDuplicatedBy:
		return tb, ta, relationDuplicates, nil
	}
	if ta.ID > tb.ID {
		ta, tb = tb, ta
	}
	return ta, tb, relationRelated, nil
}

// checkBlocks rejects a blocks link between projects and one that closes a
// cycle: a branch can only be derived inside one repository, and a cycle has
// no task to start first.
func checkBlocks(tx *sql.Tx, prereq, dependent *model.Task) error {
	if prereq.ProjectID != dependent.ProjectID {
		return fmt.Errorf("%w: %s and %s are in different projects", ErrInvalid, prereq.DisplayID, dependent.DisplayID)
	}
	var cycle int
	err := tx.QueryRow(`WITH RECURSIVE reach(id) AS (
		SELECT task_b_id FROM relations WHERE kind = 'blocks' AND task_a_id = ?1
		UNION
		SELECT r.task_b_id FROM relations r JOIN reach ON r.task_a_id = reach.id WHERE r.kind = 'blocks')
		SELECT COUNT(*) FROM reach WHERE id = ?2`, dependent.ID, prereq.ID).Scan(&cycle)
	if err != nil {
		return fmt.Errorf("check blocks cycle: %w", err)
	}
	if cycle > 0 {
		return fmt.Errorf("%w: %s already depends on %s, linking them would make a cycle", ErrInvalid, prereq.DisplayID, dependent.DisplayID)
	}
	return nil
}

// checkDuplicates rejects a duplicates link when the original is already
// recorded as a duplicate of the task: each cannot repeat the other.
func checkDuplicates(tx *sql.Tx, dup, orig *model.Task) error {
	var n int
	err := tx.QueryRow(`SELECT COUNT(*) FROM relations WHERE kind = 'duplicates' AND task_a_id = ? AND task_b_id = ?`,
		orig.ID, dup.ID).Scan(&n)
	if err != nil {
		return fmt.Errorf("check duplicates: %w", err)
	}
	if n > 0 {
		return fmt.Errorf("%w: %s is already a duplicate of %s", ErrInvalid, orig.DisplayID, dup.DisplayID)
	}
	return nil
}

// recordRelationChange writes the activity rows (one per task) and the event.
func recordRelationChange(tx *sql.Tx, actor, eventType, kind string, x, y *model.Task, added bool) error {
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
		map[string]any{"display_id": x.DisplayID, "other_display_id": y.DisplayID, "kind": kind})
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
		o, err := taskByDisplayID(tx, did)
		if err != nil {
			return invalidIfNotFound(err)
		}
		// Compared after resolving: an old ID may name a task that moved here.
		if o.ProjectID != p.ID {
			return fmt.Errorf("%w: related_to %s belongs to another project", ErrInvalid, did)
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
		if err := recordRelationChange(tx, actor, "relation.added", relationRelated, lo, hi, true); err != nil {
			return err
		}
	}
	return nil
}

// LinkTasks links two tasks. Linking an existing pair again is a no-op.
func (s *Store) LinkTasks(ctx context.Context, actor string, a, b model.DisplayID, kind string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error { return linkTx(tx, actor, a, b, kind) })
}

// linkTx is LinkTasks inside a transaction the caller owns.
func linkTx(tx *sql.Tx, actor string, a, b model.DisplayID, kind string) error {
	lo, hi, kind, err := relationTasks(tx, a, b, kind)
	if err != nil {
		return err
	}
	if kind == relationBlocks {
		if err := checkBlocks(tx, lo, hi); err != nil {
			return err
		}
	}
	if kind == relationDuplicates {
		if err := checkDuplicates(tx, lo, hi); err != nil {
			return err
		}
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
	return recordRelationChange(tx, actor, "relation.added", kind, lo, hi, true)
}

// UnlinkTasks removes a link. A missing link is ErrNotFound.
func (s *Store) UnlinkTasks(ctx context.Context, actor string, a, b model.DisplayID, kind string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		lo, hi, kind, err := relationTasks(tx, a, b, kind)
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
		return recordRelationChange(tx, actor, "relation.removed", kind, lo, hi, false)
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
