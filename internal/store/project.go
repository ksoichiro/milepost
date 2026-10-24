package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/fuda/internal/model"
	"github.com/ksoichiro/fuda/internal/rank"
)

const (
	projectCols = `id, prefix, name, description, next_task_number, archived_at, created_at, updated_at`
	typeCols    = `id, project_id, name, rank, is_default, created_at, updated_at`
	statusCols  = `id, project_id, name, category, rank, is_default, created_at, updated_at`
)

var (
	defaultTypeNames = []string{"Goal", "Feature", "Task", "Step"}

	defaultStatusSpecs = []struct {
		name string
		cat  model.Category
	}{
		{"Backlog", model.CategoryBacklog},
		{"Todo", model.CategoryTodo},
		{"In Progress", model.CategoryInProgress},
		{"Done", model.CategoryDone},
		{"Canceled", model.CategoryCanceled},
	}
)

func nowString() string { return time.Now().UTC().Format(time.RFC3339Nano) }

func parseTime(s string) (time.Time, error) {
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, fmt.Errorf("parse time %q: %w", s, err)
	}
	return t.UTC(), nil
}

// rowScanner is satisfied by *sql.Row and *sql.Rows.
type rowScanner interface{ Scan(dest ...any) error }

func scanProject(r rowScanner) (*model.Project, error) {
	var p model.Project
	var archived sql.NullString
	var created, updated string
	if err := r.Scan(&p.ID, &p.Prefix, &p.Name, &p.Description, &p.NextTaskNumber, &archived, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if archived.Valid {
		t, err := parseTime(archived.String)
		if err != nil {
			return nil, err
		}
		p.ArchivedAt = &t
	}
	if p.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if p.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &p, nil
}

func scanType(r rowScanner) (*model.TaskType, error) {
	var t model.TaskType
	var isDefault int
	var created, updated string
	if err := r.Scan(&t.ID, &t.ProjectID, &t.Name, &t.Rank, &isDefault, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	t.IsDefault = isDefault != 0
	if t.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if t.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &t, nil
}

func scanStatus(r rowScanner) (*model.Status, error) {
	var st model.Status
	var cat string
	var isDefault int
	var created, updated string
	if err := r.Scan(&st.ID, &st.ProjectID, &st.Name, &cat, &st.Rank, &isDefault, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	st.Category = model.Category(cat)
	st.IsDefault = isDefault != 0
	if st.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if st.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &st, nil
}

// notFoundIfNoRows maps sql.ErrNoRows to ErrNotFound with a description.
func notFoundIfNoRows(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrNotFound, what)
	}
	return err
}

func invalidIfNoRows(err error, what string) error {
	if errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("%w: %s", ErrInvalid, what)
	}
	return err
}

// insertEvent writes a project-level event row.
func insertEvent(tx *sql.Tx, typ, projectID string, payload map[string]any) error {
	b, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("marshal event payload: %w", err)
	}
	now := nowString()
	_, err = tx.Exec(
		`INSERT INTO events (id, at, type, project_id, payload, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
		ulid.Make().String(), now, typ, projectID, string(b), now, now)
	if err != nil {
		return fmt.Errorf("insert event: %w", err)
	}
	return nil
}

// rankAfter returns the first rank when prev is empty, else a rank after prev.
func rankAfter(prev string) (string, error) {
	if prev == "" {
		return rank.Initial(), nil
	}
	return rank.Between(prev, "")
}

// nextRank returns a rank after the last row of table in the project.
// table is always a package constant, never caller input.
func nextRank(tx *sql.Tx, table, projectID string) (string, error) {
	var last sql.NullString
	if err := tx.QueryRow(`SELECT MAX(rank) FROM `+table+` WHERE project_id = ?`, projectID).Scan(&last); err != nil {
		return "", err
	}
	return rankAfter(last.String)
}

// --- resolvers (used by the task layer) ---

func projectByPrefix(tx *sql.Tx, prefix string) (*model.Project, error) {
	p, err := scanProject(tx.QueryRow(`SELECT `+projectCols+` FROM projects WHERE prefix = ?`, prefix))
	if err != nil {
		return nil, notFoundIfNoRows(err, "project "+prefix)
	}
	return p, nil
}

func resolveType(tx *sql.Tx, projectID, name string) (*model.TaskType, error) {
	t, err := scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name))
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown type "+name)
	}
	return t, nil
}

func resolveStatus(tx *sql.Tx, projectID, name string) (*model.Status, error) {
	st, err := scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name))
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown status "+name)
	}
	return st, nil
}

func resolveMilestone(tx *sql.Tx, projectID, name string) (*model.Milestone, error) {
	var m model.Milestone
	var target, completed sql.NullString
	var created, updated string
	err := tx.QueryRow(
		`SELECT id, project_id, name, description, rank, target_date, completed_at, created_at, updated_at
		 FROM milestones WHERE project_id = ? AND lower(name) = lower(?)`, projectID, name,
	).Scan(&m.ID, &m.ProjectID, &m.Name, &m.Description, &m.Rank, &target, &completed, &created, &updated)
	if err != nil {
		return nil, invalidIfNoRows(err, "unknown milestone "+name)
	}
	if target.Valid {
		m.TargetDate = &target.String
	}
	if completed.Valid {
		t, err := parseTime(completed.String)
		if err != nil {
			return nil, err
		}
		m.CompletedAt = &t
	}
	if m.CreatedAt, err = parseTime(created); err != nil {
		return nil, err
	}
	if m.UpdatedAt, err = parseTime(updated); err != nil {
		return nil, err
	}
	return &m, nil
}

func defaultType(tx *sql.Tx, projectID string) (*model.TaskType, error) {
	return scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE project_id = ? AND is_default = 1`, projectID))
}

func defaultStatus(tx *sql.Tx, projectID string) (*model.Status, error) {
	return scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE project_id = ? AND is_default = 1`, projectID))
}

// --- projects ---

// isUniqueViolation reports whether err is a SQLite UNIQUE constraint failure.
func isUniqueViolation(err error) bool {
	return err != nil && strings.Contains(err.Error(), "UNIQUE constraint failed")
}

// CreateProject creates a project with the default task types and statuses.
func (s *Store) CreateProject(ctx context.Context, actor string, in model.CreateProjectInput) (*model.Project, error) {
	if !model.ValidPrefix(in.Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must match [A-Z][A-Z0-9]{1,9}", ErrInvalid, in.Prefix)
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrInvalid)
	}
	var out *model.Project
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		now := nowString()
		id := ulid.Make().String()
		_, err := tx.Exec(
			`INSERT INTO projects (id, prefix, name, description, next_task_number, created_at, updated_at)
			 VALUES (?, ?, ?, ?, 1, ?, ?)`, id, in.Prefix, name, in.Description, now, now)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: project prefix %s already exists", ErrConflict, in.Prefix)
			}
			return fmt.Errorf("insert project: %w", err)
		}
		prev := ""
		for _, n := range defaultTypeNames {
			r, err := rankAfter(prev)
			if err != nil {
				return err
			}
			prev = r
			if _, err := tx.Exec(
				`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
				ulid.Make().String(), id, n, r, n == "Task", now, now); err != nil {
				return fmt.Errorf("insert default type: %w", err)
			}
		}
		prev = ""
		for _, spec := range defaultStatusSpecs {
			r, err := rankAfter(prev)
			if err != nil {
				return err
			}
			prev = r
			if _, err := tx.Exec(
				`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
				ulid.Make().String(), id, spec.name, string(spec.cat), r, spec.name == "Backlog", now, now); err != nil {
				return fmt.Errorf("insert default status: %w", err)
			}
		}
		if err := insertEvent(tx, "project.created", id, map[string]any{"prefix": in.Prefix, "actor": actor}); err != nil {
			return err
		}
		out, err = projectByPrefix(tx, in.Prefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetProject returns the project with the given prefix.
func (s *Store) GetProject(ctx context.Context, prefix string) (*model.Project, error) {
	var out *model.Project
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = projectByPrefix(tx, prefix)
		return err
	})
	return out, err
}

// ListProjects lists projects ordered by prefix, hiding archived ones unless includeArchived.
func (s *Store) ListProjects(ctx context.Context, includeArchived bool) ([]model.Project, error) {
	q := `SELECT ` + projectCols + ` FROM projects`
	if !includeArchived {
		q += ` WHERE archived_at IS NULL`
	}
	q += ` ORDER BY prefix`
	out := []model.Project{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(q)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			p, err := scanProject(rows)
			if err != nil {
				return err
			}
			out = append(out, *p)
		}
		return rows.Err()
	})
	return out, err
}

// UpdateProject changes a project's prefix, name, description or archived state.
func (s *Store) UpdateProject(ctx context.Context, actor, prefix string, in model.UpdateProjectInput) (*model.Project, error) {
	if in.Prefix != nil && !model.ValidPrefix(*in.Prefix) {
		return nil, fmt.Errorf("%w: prefix %q must match [A-Z][A-Z0-9]{1,9}", ErrInvalid, *in.Prefix)
	}
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: project name is required", ErrInvalid)
	}
	var out *model.Project
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		newPrefix, name, desc := p.Prefix, p.Name, p.Description
		if in.Prefix != nil {
			newPrefix = *in.Prefix
		}
		if in.Name != nil {
			name = strings.TrimSpace(*in.Name)
		}
		if in.Description != nil {
			desc = *in.Description
		}
		var archived any
		if p.ArchivedAt != nil {
			archived = p.ArchivedAt.Format(time.RFC3339Nano)
		}
		if in.Archived != nil {
			switch {
			case !*in.Archived:
				archived = nil
			case p.ArchivedAt == nil:
				archived = nowString()
			}
		}
		_, err = tx.Exec(`UPDATE projects SET prefix = ?, name = ?, description = ?, archived_at = ?, updated_at = ? WHERE id = ?`,
			newPrefix, name, desc, archived, nowString(), p.ID)
		if err != nil {
			if isUniqueViolation(err) {
				return fmt.Errorf("%w: project prefix %s already exists", ErrConflict, newPrefix)
			}
			return fmt.Errorf("update project: %w", err)
		}
		payload := map[string]any{"prefix": newPrefix, "actor": actor}
		if newPrefix != p.Prefix {
			payload["old_prefix"] = p.Prefix
		}
		if err := insertEvent(tx, "project.updated", p.ID, payload); err != nil {
			return err
		}
		out, err = projectByPrefix(tx, newPrefix)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// --- task types ---

func typeByID(tx *sql.Tx, id string) (*model.TaskType, error) {
	t, err := scanType(tx.QueryRow(`SELECT `+typeCols+` FROM task_types WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "task type "+id)
	}
	return t, nil
}

// ListTaskTypes lists a project's task types in rank order.
func (s *Store) ListTaskTypes(ctx context.Context, prefix string) ([]model.TaskType, error) {
	out := []model.TaskType{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+typeCols+` FROM task_types WHERE project_id = ? ORDER BY rank`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			t, err := scanType(rows)
			if err != nil {
				return err
			}
			out = append(out, *t)
		}
		return rows.Err()
	})
	return out, err
}

// CreateTaskType appends a task type to a project.
func (s *Store) CreateTaskType(ctx context.Context, actor, prefix string, in model.CreateTypeInput) (*model.TaskType, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: type name is required", ErrInvalid)
	}
	var out *model.TaskType
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if err := ensureNameFree(tx, "task_types", p.ID, "", name); err != nil {
			return err
		}
		r, err := nextRank(tx, "task_types", p.ID)
		if err != nil {
			return err
		}
		if in.IsDefault {
			if _, err := tx.Exec(`UPDATE task_types SET is_default = 0 WHERE project_id = ?`, p.ID); err != nil {
				return err
			}
		}
		now := nowString()
		id := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO task_types (id, project_id, name, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, p.ID, name, r, in.IsDefault, now, now); err != nil {
			return fmt.Errorf("insert type: %w", err)
		}
		out, err = typeByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateTaskType renames a type or makes it the project default.
func (s *Store) UpdateTaskType(ctx context.Context, actor, id string, in model.UpdateTypeInput) (*model.TaskType, error) {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: type name is required", ErrInvalid)
	}
	var out *model.TaskType
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := typeByID(tx, id)
		if err != nil {
			return err
		}
		if in.IsDefault != nil && !*in.IsDefault && t.IsDefault {
			return fmt.Errorf("%w: choose another default type instead of unsetting %s", ErrInvalid, t.Name)
		}
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if err := ensureNameFree(tx, "task_types", t.ProjectID, t.ID, name); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE task_types SET name = ?, updated_at = ? WHERE id = ?`, name, nowString(), id); err != nil {
				return err
			}
		}
		if in.IsDefault != nil && *in.IsDefault && !t.IsDefault {
			if _, err := tx.Exec(`UPDATE task_types SET is_default = 0, updated_at = ? WHERE project_id = ? AND is_default = 1`, nowString(), t.ProjectID); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE task_types SET is_default = 1, updated_at = ? WHERE id = ?`, nowString(), id); err != nil {
				return err
			}
		}
		out, err = typeByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteTaskType removes a type. Tasks using it are moved to replaceWith, or
// the delete is rejected when replaceWith is nil.
func (s *Store) DeleteTaskType(ctx context.Context, actor, id string, replaceWith *string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := typeByID(tx, id)
		if err != nil {
			return err
		}
		if t.IsDefault {
			return fmt.Errorf("%w: cannot delete the default type %s", ErrConflict, t.Name)
		}
		if replaceWith != nil {
			if err := checkReplacement(*replaceWith, id, t.ProjectID, func() (string, error) {
				r, err := typeByID(tx, *replaceWith)
				if err != nil {
					return "", err
				}
				return r.ProjectID, nil
			}); err != nil {
				return err
			}
		}
		return deleteReferenced(tx, "task_types", "type_id", id, replaceWith, t.Name)
	})
}

// --- statuses ---

func statusByID(tx *sql.Tx, id string) (*model.Status, error) {
	st, err := scanStatus(tx.QueryRow(`SELECT `+statusCols+` FROM statuses WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "status "+id)
	}
	return st, nil
}

// ListStatuses lists a project's statuses in rank order.
func (s *Store) ListStatuses(ctx context.Context, prefix string) ([]model.Status, error) {
	out := []model.Status{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		rows, err := tx.Query(`SELECT `+statusCols+` FROM statuses WHERE project_id = ? ORDER BY rank`, p.ID)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			st, err := scanStatus(rows)
			if err != nil {
				return err
			}
			out = append(out, *st)
		}
		return rows.Err()
	})
	return out, err
}

// CreateStatus appends a status to a project.
func (s *Store) CreateStatus(ctx context.Context, actor, prefix string, in model.CreateStatusInput) (*model.Status, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: status name is required", ErrInvalid)
	}
	cat, err := model.ParseCategory(string(in.Category))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	var out *model.Status
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		p, err := projectByPrefix(tx, prefix)
		if err != nil {
			return err
		}
		if err := ensureNameFree(tx, "statuses", p.ID, "", name); err != nil {
			return err
		}
		r, err := nextRank(tx, "statuses", p.ID)
		if err != nil {
			return err
		}
		if in.IsDefault {
			if _, err := tx.Exec(`UPDATE statuses SET is_default = 0 WHERE project_id = ?`, p.ID); err != nil {
				return err
			}
		}
		now := nowString()
		id := ulid.Make().String()
		if _, err := tx.Exec(
			`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
			id, p.ID, name, string(cat), r, in.IsDefault, now, now); err != nil {
			return fmt.Errorf("insert status: %w", err)
		}
		out, err = statusByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateStatus renames a status, changes its category or makes it the default.
func (s *Store) UpdateStatus(ctx context.Context, actor, id string, in model.UpdateStatusInput) (*model.Status, error) {
	if in.Name != nil && strings.TrimSpace(*in.Name) == "" {
		return nil, fmt.Errorf("%w: status name is required", ErrInvalid)
	}
	if in.Category != nil {
		if _, err := model.ParseCategory(string(*in.Category)); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrInvalid, err)
		}
	}
	var out *model.Status
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := statusByID(tx, id)
		if err != nil {
			return err
		}
		if in.IsDefault != nil && !*in.IsDefault && st.IsDefault {
			return fmt.Errorf("%w: choose another default status instead of unsetting %s", ErrInvalid, st.Name)
		}
		if in.Category != nil && *in.Category != st.Category {
			if err := ensureCategoryRemains(tx, st); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE statuses SET category = ?, updated_at = ? WHERE id = ?`, string(*in.Category), nowString(), id); err != nil {
				return err
			}
		}
		if in.Name != nil {
			name := strings.TrimSpace(*in.Name)
			if err := ensureNameFree(tx, "statuses", st.ProjectID, st.ID, name); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE statuses SET name = ?, updated_at = ? WHERE id = ?`, name, nowString(), id); err != nil {
				return err
			}
		}
		if in.IsDefault != nil && *in.IsDefault && !st.IsDefault {
			if _, err := tx.Exec(`UPDATE statuses SET is_default = 0, updated_at = ? WHERE project_id = ? AND is_default = 1`, nowString(), st.ProjectID); err != nil {
				return err
			}
			if _, err := tx.Exec(`UPDATE statuses SET is_default = 1, updated_at = ? WHERE id = ?`, nowString(), id); err != nil {
				return err
			}
		}
		out, err = statusByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteStatus removes a status. Tasks using it are moved to replaceWith, or
// the delete is rejected when replaceWith is nil.
func (s *Store) DeleteStatus(ctx context.Context, actor, id string, replaceWith *string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		st, err := statusByID(tx, id)
		if err != nil {
			return err
		}
		if st.IsDefault {
			return fmt.Errorf("%w: cannot delete the default status %s", ErrConflict, st.Name)
		}
		if err := ensureCategoryRemains(tx, st); err != nil {
			return err
		}
		if replaceWith != nil {
			if err := checkReplacement(*replaceWith, id, st.ProjectID, func() (string, error) {
				r, err := statusByID(tx, *replaceWith)
				if err != nil {
					return "", err
				}
				return r.ProjectID, nil
			}); err != nil {
				return err
			}
		}
		return deleteReferenced(tx, "statuses", "status_id", id, replaceWith, st.Name)
	})
}

// ensureCategoryRemains rejects removing st's category from its project when
// st is the last status that is done or canceled.
func ensureCategoryRemains(tx *sql.Tx, st *model.Status) error {
	if st.Category != model.CategoryDone && st.Category != model.CategoryCanceled {
		return nil
	}
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM statuses WHERE project_id = ? AND category = ? AND id <> ?`,
		st.ProjectID, string(st.Category), st.ID).Scan(&n); err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("%w: project needs at least one %s status", ErrConflict, st.Category)
	}
	return nil
}

// --- shared helpers for types and statuses ---

// ensureNameFree returns ErrConflict when another row of table in the project
// already uses name (case-insensitive). table is a package constant.
func ensureNameFree(tx *sql.Tx, table, projectID, selfID, name string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE project_id = ? AND lower(name) = lower(?) AND id <> ?`,
		projectID, name, selfID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: name %q already exists", ErrConflict, name)
	}
	return nil
}

// checkReplacement validates a replaceWith ID: not the deleted row itself and
// in the same project. lookup returns the project of the replacement row.
func checkReplacement(replaceID, deletedID, projectID string, lookup func() (string, error)) error {
	if replaceID == deletedID {
		return fmt.Errorf("%w: replace_with must differ from the deleted row", ErrInvalid)
	}
	pid, err := lookup()
	if errors.Is(err, ErrNotFound) {
		return fmt.Errorf("%w: replace_with %s does not exist", ErrInvalid, replaceID)
	}
	if err != nil {
		return err
	}
	if pid != projectID {
		return fmt.Errorf("%w: replace_with belongs to another project", ErrInvalid)
	}
	return nil
}

// deleteReferenced reassigns tasks pointing at id (column col of tasks) to
// replaceWith, or rejects with ErrConflict when tasks exist and there is no
// replacement, then deletes the row. table and col are package constants.
func deleteReferenced(tx *sql.Tx, table, col, id string, replaceWith *string, name string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM tasks WHERE `+col+` = ?`, id).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		if replaceWith == nil {
			return fmt.Errorf("%w: %s is used by %d task(s), pass replace_with", ErrConflict, name, n)
		}
		if _, err := tx.Exec(`UPDATE tasks SET `+col+` = ?, updated_at = ? WHERE `+col+` = ?`, *replaceWith, nowString(), id); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(`DELETE FROM `+table+` WHERE id = ?`, id); err != nil {
		return err
	}
	return nil
}
