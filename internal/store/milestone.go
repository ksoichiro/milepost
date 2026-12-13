package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const milestoneCols = `id, project_id, name, description, rank, target_date, completed_at, created_at, updated_at`

func scanMilestone(r rowScanner) (*model.Milestone, error) {
	var m model.Milestone
	var target, completed sql.NullString
	var created, updated string
	if err := r.Scan(&m.ID, &m.ProjectID, &m.Name, &m.Description, &m.Rank, &target, &completed, &created, &updated); err != nil {
		return nil, err
	}
	m.TargetDate = nullStr(target)
	if completed.Valid {
		t, err := parseTime(completed.String)
		if err != nil {
			return nil, err
		}
		m.CompletedAt = &t
	}
	var err error
	if m.CreatedAt, m.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &m, nil
}

func milestoneByID(tx *sql.Tx, id string) (*model.Milestone, error) {
	m, err := scanMilestone(tx.QueryRow(`SELECT `+milestoneCols+` FROM milestones WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "milestone "+id)
	}
	return m, nil
}

func validTargetDate(d *string) error {
	if d == nil {
		return nil
	}
	if _, err := time.Parse("2006-01-02", *d); err != nil {
		return fmt.Errorf("%w: target_date %q must be YYYY-MM-DD", ErrInvalid, *d)
	}
	return nil
}

func milestoneEvent(tx *sql.Tx, typ, actor string, m *model.Milestone) error {
	return namedEvent(tx, actor, typ, m.ProjectID, m.ID, m.Name)
}

// GetMilestone returns a milestone by ID.
func (s *Store) GetMilestone(ctx context.Context, id string) (*model.Milestone, error) {
	var m *model.Milestone
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		var err error
		m, err = milestoneByID(tx, id)
		return err
	})
	return m, err
}

// ListMilestones lists the milestones of a project in rank order.
func (s *Store) ListMilestones(ctx context.Context, prefix string) ([]model.Milestone, error) {
	return listByRank(ctx, s, "milestones", milestoneCols, prefix, scanMilestone)
}

// ListMilestoneSummaries is ListMilestones plus open and done task counts.
func (s *Store) ListMilestoneSummaries(ctx context.Context, prefix string) ([]model.MilestoneSummary, error) {
	out := []model.MilestoneSummary{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+aliasCols("m", milestoneCols)+`, `+openCountExpr+`, `+doneCountExpr+`
FROM milestones m
LEFT JOIN tasks t ON t.milestone_id = m.id AND `+scheduleTemplateCond+`
LEFT JOIN statuses s ON s.id = t.status_id
WHERE m.project_id = ? GROUP BY m.id ORDER BY m.rank`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var open, done int64
			m, err := scanMilestone(extraScanner{rows, []any{&open, &done}})
			if err != nil {
				return err
			}
			out = append(out, model.MilestoneSummary{Milestone: *m, OpenTaskCount: open, DoneTaskCount: done})
		}
		return rows.Err()
	})
	return out, err
}

// CreateMilestone appends a milestone to the project.
func (s *Store) CreateMilestone(ctx context.Context, actor, prefix string, in model.CreateMilestoneInput) (*model.Milestone, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: milestone name is required", ErrInvalid)
	}
	if err := validTargetDate(in.TargetDate); err != nil {
		return nil, err
	}
	var out *model.Milestone
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if err := ensureNameFree(tx, "milestones", p.ID, "", name); err != nil {
			return err
		}
		r, err := nextRank(tx, "milestones", p.ID)
		if err != nil {
			return err
		}
		id := ulid.Make().String()
		now := nowString()
		if _, err := tx.Exec(
			`INSERT INTO milestones (id, project_id, name, description, rank, target_date, created_at, updated_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, id, p.ID, name, in.Description, r, in.TargetDate, now, now); err != nil {
			return fmt.Errorf("insert milestone: %w", err)
		}
		if out, err = milestoneByID(tx, id); err != nil {
			return err
		}
		return milestoneEvent(tx, "milestone.created", actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateMilestone changes a milestone's name, description, target date or completion.
func (s *Store) UpdateMilestone(ctx context.Context, actor, id string, in model.UpdateMilestoneInput) (*model.Milestone, error) {
	if in.ClearTargetDate && in.TargetDate != nil {
		return nil, fmt.Errorf("%w: target_date and clear_target_date are mutually exclusive", ErrInvalid)
	}
	if err := validTargetDate(in.TargetDate); err != nil {
		return nil, err
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: milestone name is required", ErrInvalid)
	}
	var out *model.Milestone
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		m, err := milestoneByID(tx, id)
		if err != nil {
			return err
		}
		name, desc, target := m.Name, m.Description, m.TargetDate
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
			if err := ensureNameFree(tx, "milestones", m.ProjectID, m.ID, name); err != nil {
				return err
			}
		}
		if in.Description != nil {
			desc = *in.Description
		}
		if in.TargetDate != nil {
			target = in.TargetDate
		}
		if in.ClearTargetDate {
			target = nil
		}
		var completed any
		if m.CompletedAt != nil {
			completed = formatTime(*m.CompletedAt)
		}
		completedChanged := false
		if in.Completed != nil {
			switch {
			case !*in.Completed:
				completedChanged = m.CompletedAt != nil
				completed = nil
			case m.CompletedAt == nil:
				completedChanged = true
				completed = nowString()
			}
		}
		if name == m.Name && desc == m.Description && derefStr(target) == derefStr(m.TargetDate) && !completedChanged {
			out = m
			return nil
		}
		if _, err := tx.Exec(
			`UPDATE milestones SET name = ?, description = ?, target_date = ?, completed_at = ?, updated_at = ? WHERE id = ?`,
			name, desc, target, completed, nowString(), m.ID); err != nil {
			return fmt.Errorf("update milestone: %w", err)
		}
		if out, err = milestoneByID(tx, m.ID); err != nil {
			return err
		}
		return milestoneEvent(tx, "milestone.updated", actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteMilestone deletes a milestone and clears it on the tasks that used it.
func (s *Store) DeleteMilestone(ctx context.Context, actor, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		m, err := milestoneByID(tx, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT id FROM tasks WHERE milestone_id = ?`, m.ID)
		if err != nil {
			return err
		}
		var taskIDs []string
		for rows.Next() {
			var tid string
			if err := rows.Scan(&tid); err != nil {
				_ = rows.Close()
				return err
			}
			taskIDs = append(taskIDs, tid)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, tid := range taskIDs {
			if err := appendActivity(tx, tid, actor, "milestone", &m.Name, nil); err != nil {
				return err
			}
		}
		if _, err := tx.Exec(`UPDATE tasks SET milestone_id = NULL, updated_at = ? WHERE milestone_id = ?`, nowString(), m.ID); err != nil {
			return fmt.Errorf("detach tasks: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM milestones WHERE id = ?`, m.ID); err != nil {
			return fmt.Errorf("delete milestone: %w", err)
		}
		return milestoneEvent(tx, "milestone.deleted", actor, m)
	})
}

// MoveMilestone repositions a milestone. After and Before take milestone IDs.
func (s *Store) MoveMilestone(ctx context.Context, actor, id string, in model.MoveInput) (*model.Milestone, error) {
	target, err := parseMove(in)
	if err != nil {
		return nil, err
	}
	var out *model.Milestone
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		m, err := milestoneByID(tx, id)
		if err != nil {
			return err
		}
		if err := moveRanked(tx, "milestones", "milestone", m.ProjectID, m.ID, target); err != nil {
			return err
		}
		if out, err = milestoneByID(tx, m.ID); err != nil {
			return err
		}
		return milestoneEvent(tx, "milestone.moved", actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}
