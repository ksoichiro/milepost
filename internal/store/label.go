package store

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const labelCols = `id, project_id, name, color, description, created_at, updated_at`

var labelColorRE = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

func scanLabel(r rowScanner) (*model.Label, error) {
	var l model.Label
	var created, updated string
	if err := r.Scan(&l.ID, &l.ProjectID, &l.Name, &l.Color, &l.Description, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if l.CreatedAt, l.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &l, nil
}

func labelByID(tx *sql.Tx, id string) (*model.Label, error) {
	l, err := scanLabel(tx.QueryRow(`SELECT `+labelCols+` FROM labels WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "label "+id)
	}
	return l, nil
}

func validLabelColor(c string) error {
	if c != "" && !labelColorRE.MatchString(c) {
		return fmt.Errorf("%w: label color %q must be #rrggbb", ErrInvalid, c)
	}
	return nil
}

func labelEvent(tx *sql.Tx, typ, actor string, l *model.Label) error {
	return namedEvent(tx, actor, typ, l.ProjectID, l.ID, l.Name)
}

// ListLabelSummaries lists the labels of a project by name with open and done
// task counts.
func (s *Store) ListLabelSummaries(ctx context.Context, prefix string) ([]model.LabelSummary, error) {
	out := []model.LabelSummary{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+aliasCols("l", labelCols)+`, `+openCountExpr+`, `+doneCountExpr+`
FROM labels l
LEFT JOIN task_labels tl ON tl.label_id = l.id
LEFT JOIN tasks t ON t.id = tl.task_id AND `+scheduleTemplateCond+`
LEFT JOIN statuses s ON s.id = t.status_id
WHERE l.project_id = ? GROUP BY l.id ORDER BY lower(l.name), l.id`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var open, done int64
			l, err := scanLabel(extraScanner{rows, []any{&open, &done}})
			if err != nil {
				return err
			}
			out = append(out, model.LabelSummary{Label: *l, OpenTaskCount: open, DoneTaskCount: done})
		}
		return rows.Err()
	})
	return out, err
}

// CreateLabel adds a label to the project.
func (s *Store) CreateLabel(ctx context.Context, actor, prefix string, in model.CreateLabelInput) (*model.Label, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: label name is required", ErrInvalid)
	}
	if err := validLabelColor(in.Color); err != nil {
		return nil, err
	}
	var out *model.Label
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		out, err = insertLabelTx(tx, actor, p.ID, name, in.Color, in.Description)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// insertLabelTx adds a label to a project and records the event. CreateLabel
// and applying a refine proposal share it.
func insertLabelTx(tx *sql.Tx, actor, projectID, name, color, description string) (*model.Label, error) {
	if err := ensureNameFree(tx, "labels", projectID, "", name); err != nil {
		return nil, err
	}
	id := ulid.Make().String()
	now := nowString()
	if _, err := tx.Exec(
		`INSERT INTO labels (id, project_id, name, color, description, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`, id, projectID, name, color, description, now, now); err != nil {
		return nil, fmt.Errorf("insert label: %w", err)
	}
	l, err := labelByID(tx, id)
	if err != nil {
		return nil, err
	}
	return l, labelEvent(tx, "label.created", actor, l)
}

// UpdateLabel changes a label's name, color or description.
func (s *Store) UpdateLabel(ctx context.Context, actor, id string, in model.UpdateLabelInput) (*model.Label, error) {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: label name is required", ErrInvalid)
	}
	if in.Color != nil {
		if err := validLabelColor(*in.Color); err != nil {
			return nil, err
		}
	}
	var out *model.Label
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		l, err := labelByID(tx, id)
		if err != nil {
			return err
		}
		name, color, desc := l.Name, l.Color, l.Description
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
			if err := ensureNameFree(tx, "labels", l.ProjectID, l.ID, name); err != nil {
				return err
			}
		}
		if in.Color != nil {
			color = *in.Color
		}
		if in.Description != nil {
			desc = *in.Description
		}
		if name == l.Name && color == l.Color && desc == l.Description {
			out = l
			return nil
		}
		if _, err := tx.Exec(`UPDATE labels SET name = ?, color = ?, description = ?, updated_at = ? WHERE id = ?`,
			name, color, desc, nowString(), l.ID); err != nil {
			return fmt.Errorf("update label: %w", err)
		}
		if out, err = labelByID(tx, l.ID); err != nil {
			return err
		}
		return labelEvent(tx, "label.updated", actor, out)
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteLabel deletes a label and removes it from the tasks that carried it.
func (s *Store) DeleteLabel(ctx context.Context, actor, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		l, err := labelByID(tx, id)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT task_id FROM task_labels WHERE label_id = ? ORDER BY task_id`, l.ID)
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
		labels, err := loadTaskLabels(tx, taskIDs)
		if err != nil {
			return err
		}
		now := nowString()
		for _, tid := range taskIDs {
			var before, after []string
			for _, tl := range labels[tid] {
				before = append(before, tl.Name)
				if tl.ID != l.ID {
					after = append(after, tl.Name)
				}
			}
			if err := appendActivity(tx, tid, actor, "labels", labelNames(before), labelNames(after)); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE tasks SET updated_at = ? WHERE id = ?`, now, tid); err != nil {
				return fmt.Errorf("touch task: %w", err)
			}
		}
		if _, err := tx.Exec(`DELETE FROM labels WHERE id = ?`, l.ID); err != nil {
			return fmt.Errorf("delete label: %w", err)
		}
		return labelEvent(tx, "label.deleted", actor, l)
	})
}

// labelNames joins label names for the activity log. No labels is nil.
func labelNames(names []string) *string {
	return strOrNil(strings.Join(names, ", "))
}

// loadTaskLabels returns the labels of the given tasks by task ID, ordered by
// name, in one query so a list page costs one round trip.
func loadTaskLabels(tx *sql.Tx, taskIDs []string) (map[string][]model.TaskLabel, error) {
	out := map[string][]model.TaskLabel{}
	if len(taskIDs) == 0 {
		return out, nil
	}
	args := make([]any, len(taskIDs))
	for i, id := range taskIDs {
		args[i] = id
	}
	rows, err := tx.Query(`SELECT tl.task_id, l.id, l.name, l.color
		FROM task_labels tl JOIN labels l ON l.id = tl.label_id
		WHERE tl.task_id IN (`+strings.TrimSuffix(strings.Repeat("?,", len(taskIDs)), ",")+`)
		ORDER BY lower(l.name), l.id`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID string
		var l model.TaskLabel
		if err := rows.Scan(&taskID, &l.ID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		out[taskID] = append(out[taskID], l)
	}
	return out, rows.Err()
}

// fillLabels sets Labels on the given tasks (never nil).
func fillLabels(tx *sql.Tx, tasks ...*model.Task) error {
	ids := make([]string, len(tasks))
	for i, t := range tasks {
		ids[i] = t.ID
	}
	labels, err := loadTaskLabels(tx, ids)
	if err != nil {
		return fmt.Errorf("load labels: %w", err)
	}
	for _, t := range tasks {
		t.Labels = labels[t.ID]
		if t.Labels == nil {
			t.Labels = []model.TaskLabel{}
		}
	}
	return nil
}

// resolveLabels resolves label names (case-insensitive, duplicates folded)
// within a project. An unknown name is ErrInvalid.
func resolveLabels(tx *sql.Tx, projectID string, names []string) ([]model.Label, error) {
	var out []model.Label
	seen := map[string]bool{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		l, err := scanLabel(tx.QueryRow(`SELECT `+labelCols+` FROM labels WHERE project_id = ? AND lower(name) = lower(?)`, projectID, n))
		if err != nil {
			return nil, invalidIfNoRows(err, "unknown label "+n)
		}
		if !seen[l.ID] {
			seen[l.ID] = true
			out = append(out, *l)
		}
	}
	return out, nil
}

// checkLabelEdit refuses label edits that do not say one thing: a replacement
// together with an add or remove, or a name both added and removed.
func checkLabelEdit(in model.UpdateTaskInput) error {
	if in.Labels != nil && (len(in.AddLabels) > 0 || len(in.RemoveLabels) > 0) {
		return fmt.Errorf("%w: labels replaces the labels and cannot be combined with add_labels or remove_labels", ErrInvalid)
	}
	for _, a := range in.AddLabels {
		for _, r := range in.RemoveLabels {
			if strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(r)) {
				return fmt.Errorf("%w: label %s is both added and removed", ErrInvalid, strings.TrimSpace(a))
			}
		}
	}
	return nil
}

// editedLabelNames returns the label names of cur after adding add and
// removing remove. Every name must exist in the project, so a typo is an
// error rather than a silent no-op. Removing a label cur lacks is fine.
func editedLabelNames(tx *sql.Tx, cur *model.Task, add, remove []string) ([]string, error) {
	added, err := resolveLabels(tx, cur.ProjectID, add)
	if err != nil {
		return nil, err
	}
	removed, err := resolveLabels(tx, cur.ProjectID, remove)
	if err != nil {
		return nil, err
	}
	drop := map[string]bool{}
	for _, l := range removed {
		drop[l.ID] = true
	}
	names := []string{}
	for _, l := range cur.Labels {
		if !drop[l.ID] {
			names = append(names, l.Name)
		}
	}
	for _, l := range added {
		names = append(names, l.Name)
	}
	return names, nil
}

// setTaskLabels replaces the labels of cur with names and returns the activity
// change, or nil when the set is unchanged.
func setTaskLabels(tx *sql.Tx, cur *model.Task, names []string) (*fieldChange, error) {
	want, err := resolveLabels(tx, cur.ProjectID, names)
	if err != nil {
		return nil, err
	}
	have := map[string]bool{}
	var oldNames []string
	for _, l := range cur.Labels {
		have[l.ID] = true
		oldNames = append(oldNames, l.Name)
	}
	wantIDs := map[string]bool{}
	var newNames []string
	for _, l := range want {
		wantIDs[l.ID] = true
		newNames = append(newNames, l.Name)
	}
	if len(have) == len(wantIDs) {
		same := true
		for id := range wantIDs {
			if !have[id] {
				same = false
				break
			}
		}
		if same {
			return nil, nil
		}
	}
	if _, err := tx.Exec(`DELETE FROM task_labels WHERE task_id = ?`, cur.ID); err != nil {
		return nil, fmt.Errorf("clear task labels: %w", err)
	}
	for _, l := range want {
		if _, err := tx.Exec(`INSERT INTO task_labels (task_id, label_id) VALUES (?, ?)`, cur.ID, l.ID); err != nil {
			return nil, fmt.Errorf("insert task label: %w", err)
		}
	}
	// Names for the log come in name order like the labels shown on the task.
	slices.SortFunc(newNames, func(a, b string) int { return strings.Compare(strings.ToLower(a), strings.ToLower(b)) })
	return &fieldChange{"labels", labelNames(oldNames), labelNames(newNames)}, nil
}

// loadAllTaskLabels returns the labels of every task by task ID, for export.
func loadAllTaskLabels(tx *sql.Tx) (map[string][]model.TaskLabel, error) {
	out := map[string][]model.TaskLabel{}
	rows, err := tx.Query(`SELECT tl.task_id, l.id, l.name, l.color
		FROM task_labels tl JOIN labels l ON l.id = tl.label_id ORDER BY lower(l.name), l.id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var taskID string
		var l model.TaskLabel
		if err := rows.Scan(&taskID, &l.ID, &l.Name, &l.Color); err != nil {
			return nil, err
		}
		out[taskID] = append(out[taskID], l)
	}
	return out, rows.Err()
}
