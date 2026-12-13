package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// MoveTaskToProject moves a task to another project, where it gets the next
// number, and keeps its old number as an alias so the old display ID still
// resolves (inbox design 4). Type, status and labels are matched by name in
// the target, the milestone is cleared. A task tied to its project's
// repository or task tree is refused (4.4).
func (s *Store) MoveTaskToProject(ctx context.Context, actor string, id model.DisplayID, in model.MoveTaskToProjectInput) (*model.MoveTaskToProjectResult, error) {
	prefix := strings.ToUpper(strings.TrimSpace(in.Project))
	if prefix == "" {
		return nil, fmt.Errorf("%w: project is required", ErrInvalid)
	}
	var out *model.MoveTaskToProjectResult
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var err error
		out, err = moveTaskTx(tx, actor, id, prefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// moveTaskTx is MoveTaskToProject inside a transaction, so an inbox sort can
// move the task in the transaction that records its result. Every refusal
// comes before the first write, so a refused move leaves tx usable.
func moveTaskTx(tx *sql.Tx, actor string, id model.DisplayID, prefix string) (*model.MoveTaskToProjectResult, error) {
	var out *model.MoveTaskToProjectResult
	err := func() error {
		cur, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		if err := fillLabels(tx, cur); err != nil {
			return err
		}
		target, err := projectByPrefix(tx, prefix)
		if err != nil {
			return invalidIfNotFound(err)
		}
		switch {
		case target.ID == cur.ProjectID:
			return fmt.Errorf("%w: %s is already in project %s", ErrInvalid, cur.DisplayID, target.Prefix)
		case target.ArchivedAt != nil:
			return fmt.Errorf("%w: project %s is archived", ErrInvalid, target.Prefix)
		}
		if err := checkMovable(tx, cur); err != nil {
			return err
		}

		var changes []model.MoveChange
		change := func(field string, old, new *string) {
			changes = append(changes, model.MoveChange{Field: field, Old: old, New: new})
		}
		typ, err := mapType(tx, target.ID, cur.TypeName)
		if err != nil {
			return err
		}
		if typ.Name != cur.TypeName {
			change("type", &cur.TypeName, &typ.Name)
		}
		st, err := mapStatus(tx, target.ID, cur.StatusName, cur.StatusCategory)
		if err != nil {
			return err
		}
		if st.Name != cur.StatusName {
			change("status", &cur.StatusName, &st.Name)
		}
		if cur.MilestoneName != nil {
			change("milestone", cur.MilestoneName, nil)
		}
		oldLabels := make([]string, len(cur.Labels))
		for i, l := range cur.Labels {
			oldLabels[i] = l.Name
		}
		labelIDs, newLabels, err := mapLabels(tx, target.ID, oldLabels)
		if err != nil {
			return err
		}
		if !slices.Equal(oldLabels, newLabels) {
			change("labels", labelNames(oldLabels), labelNames(newLabels))
		}

		rnk, err := newTaskRank(tx, target.ID, false)
		if err != nil {
			return err
		}
		now := nowString()
		// completed_at follows the category, which changes only when the
		// target has no status of it.
		completed := any(nil)
		if st.Category.IsFinished() {
			completed = now
			if cur.CompletedAt != nil {
				completed = formatTime(*cur.CompletedAt)
			}
		}
		if _, err := tx.Exec(`INSERT INTO task_aliases (project_id, number, task_id, created_at) VALUES (?, ?, ?, ?)`,
			cur.ProjectID, cur.Number, cur.ID, now); err != nil {
			return fmt.Errorf("insert task alias: %w", err)
		}
		if _, err := tx.Exec(`UPDATE tasks SET project_id = ?, number = ?, type_id = ?, status_id = ?, milestone_id = NULL,
			rank = ?, completed_at = ?, updated_at = ? WHERE id = ?`,
			target.ID, target.NextTaskNumber, typ.ID, st.ID, rnk, completed, now, cur.ID); err != nil {
			return fmt.Errorf("move task: %w", err)
		}
		if _, err := tx.Exec(`UPDATE projects SET next_task_number = next_task_number + 1 WHERE id = ?`, target.ID); err != nil {
			return fmt.Errorf("advance task number: %w", err)
		}
		if _, err := tx.Exec(`DELETE FROM task_labels WHERE task_id = ?`, cur.ID); err != nil {
			return fmt.Errorf("clear labels: %w", err)
		}
		for _, lid := range labelIDs {
			if _, err := tx.Exec(`INSERT INTO task_labels (task_id, label_id) VALUES (?, ?)`, cur.ID, lid); err != nil {
				return fmt.Errorf("set label: %w", err)
			}
		}
		// The chats about the task follow it, so its Ask tab keeps them. They run
		// in the target's working directory from their next start on.
		if _, err := tx.Exec(`UPDATE agent_sessions SET project_id = ? WHERE kind = 'chat' AND subject_task_id = ?`, target.ID, cur.ID); err != nil {
			return fmt.Errorf("move chats: %w", err)
		}

		newID := model.DisplayID{Prefix: target.Prefix, Number: target.NextTaskNumber}.String()
		if err := appendActivity(tx, cur.ID, actor, "project", &cur.DisplayID, &newID); err != nil {
			return err
		}
		for _, c := range changes {
			if err := appendActivity(tx, cur.ID, actor, c.Field, c.Old, c.New); err != nil {
				return err
			}
		}
		if err := appendEvent(tx, actor, "task.moved", target.ID, &cur.ID, map[string]any{
			"display_id": newID, "old_display_id": cur.DisplayID, "old_project_id": cur.ProjectID}); err != nil {
			return err
		}
		t, err := taskWithLabels(tx, cur.ID)
		if err != nil {
			return err
		}
		if changes == nil {
			changes = []model.MoveChange{}
		}
		out = &model.MoveTaskToProjectResult{Task: *t, OldDisplayID: cur.DisplayID, Changes: changes}
		return nil
	}()
	if err != nil {
		return nil, err
	}
	return out, nil
}

// checkMovable refuses a task whose agent sessions, branches or pull requests
// tie it to its project's repository, and a task with a refinement in
// progress, whose result would land in the wrong project. A parent, children
// and blocks links may cross projects, so the move keeps them. Chats about the
// task (subject_task_id) are not task sessions: they move with it.
func checkMovable(tx *sql.Tx, t *model.Task) error {
	var isTemplate bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM schedules WHERE template_task_id = ?)`, t.ID).Scan(&isTemplate); err != nil {
		return fmt.Errorf("check schedule template: %w", err)
	}
	if isTemplate {
		return fmt.Errorf("%w: task is the template of a schedule", ErrConflict)
	}
	checks := []struct {
		query, reason string
	}{
		{`SELECT EXISTS (SELECT 1 FROM agent_sessions WHERE task_id = ?)`, "has agent sessions"},
		{`SELECT EXISTS (SELECT 1 FROM task_branches WHERE task_id = ?)`, "has recorded branches"},
		{`SELECT EXISTS (SELECT 1 FROM pull_requests WHERE task_id = ?)`, "has linked pull requests"},
	}
	for _, c := range checks {
		var found bool
		if err := tx.QueryRow(c.query, t.ID).Scan(&found); err != nil {
			return fmt.Errorf("check %s: %w", c.reason, err)
		}
		if found {
			return fmt.Errorf("%w: %s %s, which belong to its project", ErrInvalid, t.DisplayID, c.reason)
		}
	}
	var running bool
	if err := tx.QueryRow(`SELECT EXISTS (SELECT 1 FROM refinements WHERE task_id = ? AND state = 'running')`, t.ID).Scan(&running); err != nil {
		return fmt.Errorf("check refinements: %w", err)
	}
	if running {
		return fmt.Errorf("%w: %s has a refinement in progress", ErrConflict, t.DisplayID)
	}
	return nil
}

// mapType returns the target's type of the same name, else its default type.
func mapType(tx *sql.Tx, projectID, name string) (*model.TaskType, error) {
	t, err := resolveType(tx, projectID, name)
	if errors.Is(err, ErrInvalid) {
		return defaultType(tx, projectID)
	}
	return t, err
}

// mapStatus returns the target's status of the same name and category, else
// its first status of the category by rank, else its default status. A name
// match of another category is skipped so an open task never lands closed.
func mapStatus(tx *sql.Tx, projectID, name string, cat model.Category) (*model.Status, error) {
	st, err := scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses
		WHERE project_id = ? AND category = ?
		ORDER BY lower(name) = lower(?) DESC, rank, id LIMIT 1`, projectID, string(cat), name))
	if errors.Is(err, sql.ErrNoRows) {
		return defaultStatus(tx, projectID)
	}
	return st, err
}

// mapLabels returns the IDs and names, by name, of the target's labels that
// match names. The others are dropped.
func mapLabels(tx *sql.Tx, projectID string, names []string) ([]string, []string, error) {
	ids, kept := []string{}, []string{}
	for _, n := range names {
		var id, name string
		err := tx.QueryRow(`SELECT id, name FROM labels WHERE project_id = ? AND lower(name) = lower(?)`, projectID, n).Scan(&id, &name)
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("match label %s: %w", n, err)
		}
		ids = append(ids, id)
		kept = append(kept, name)
	}
	return ids, kept, nil
}

// TaskProject returns the project the task named by id is in now. An old
// display ID of a moved task names its current project, not the one in the
// ID, so callers that need the project read it here instead of from id.Prefix.
func (s *Store) TaskProject(ctx context.Context, id model.DisplayID) (*model.Project, error) {
	var out *model.Project
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		t, err := taskByDisplayID(tx, id)
		if err != nil {
			return err
		}
		out, err = scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE id = ?`, t.ProjectID))
		return err
	})
	return out, err
}

// ListMovedOut lists the tasks moved out of the project since the given time
// that are not back in it, newest move first, one row per task with the
// latest ID it had in the project. The inbox's "Sorted recently" list uses it.
func (s *Store) ListMovedOut(ctx context.Context, prefix string, since time.Time) ([]model.MovedOutTask, error) {
	out := []model.MovedOutTask{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		// Aliases of one task in one project are ordered by number, which
		// only grows, so the largest is the latest move out.
		rows, err := tx.Query(`SELECT a.task_id, a.number, a.created_at FROM task_aliases a
			JOIN tasks t ON t.id = a.task_id
			WHERE a.project_id = ? AND t.project_id <> a.project_id AND a.created_at >= ?
			AND a.number = (SELECT MAX(b.number) FROM task_aliases b WHERE b.project_id = a.project_id AND b.task_id = a.task_id)
			ORDER BY a.created_at DESC, a.number DESC`, p.ID, formatTime(since))
		if err != nil {
			return err
		}
		type row struct {
			taskID string
			number int64
			at     string
		}
		var found []row
		for rows.Next() {
			var r row
			if err := rows.Scan(&r.taskID, &r.number, &r.at); err != nil {
				_ = rows.Close()
				return err
			}
			found = append(found, r)
		}
		if err := rows.Close(); err != nil {
			return err
		}
		for _, r := range found {
			t, err := taskWithLabels(tx, r.taskID)
			if err != nil {
				return err
			}
			at, err := parseTime(r.at)
			if err != nil {
				return err
			}
			out = append(out, model.MovedOutTask{
				OldDisplayID: model.DisplayID{Prefix: p.Prefix, Number: r.number}.String(),
				MovedAt:      at,
				Task:         *t,
			})
		}
		return nil
	})
	return out, err
}
