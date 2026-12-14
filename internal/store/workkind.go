package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const workKindCols = `id, name, color, description, refine_instructions, agent_instructions, skip_auto_start, created_at, updated_at`

func scanWorkKind(r rowScanner) (*model.WorkKind, error) {
	var k model.WorkKind
	var created, updated string
	if err := r.Scan(&k.ID, &k.Name, &k.Color, &k.Description, &k.RefineInstructions, &k.AgentInstructions, &k.SkipAutoStart, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if k.CreatedAt, k.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &k, nil
}

func listWorkKindsTx(tx *sql.Tx) ([]model.WorkKind, error) {
	out, err := queryAll(tx, `SELECT `+workKindCols+` FROM work_kinds ORDER BY lower(name), id`, scanWorkKind)
	if err != nil {
		return nil, fmt.Errorf("list work kinds: %w", err)
	}
	if out == nil {
		out = []model.WorkKind{}
	}
	return out, nil
}

// ListWorkKinds returns the server-wide work kinds by name.
func (s *Store) ListWorkKinds(ctx context.Context) ([]model.WorkKind, error) {
	var out []model.WorkKind
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = listWorkKindsTx(tx)
		return err
	})
	return out, err
}

func workKindByID(tx *sql.Tx, id string) (*model.WorkKind, error) {
	k, err := scanWorkKind(tx.QueryRow(`SELECT `+workKindCols+` FROM work_kinds WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "work kind "+id)
	}
	return k, nil
}

func ensureWorkKindNameFree(tx *sql.Tx, selfID, name string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM work_kinds WHERE lower(name) = lower(?) AND id <> ?`, name, selfID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: work kind %q already exists", ErrConflict, name)
	}
	return nil
}

// CreateWorkKind adds a server-wide work kind.
func (s *Store) CreateWorkKind(ctx context.Context, in model.CreateWorkKindInput) (*model.WorkKind, error) {
	in, err := model.NormalizeWorkKind(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	var out *model.WorkKind
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := ensureWorkKindNameFree(tx, "", in.Name); err != nil {
			return err
		}
		id, now := ulid.Make().String(), nowString()
		if _, err := tx.Exec(`INSERT INTO work_kinds (`+workKindCols+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, in.Name, in.Color, in.Description, in.RefineInstructions, in.AgentInstructions, in.SkipAutoStart, now, now); err != nil {
			return fmt.Errorf("insert work kind: %w", err)
		}
		out, err = workKindByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateWorkKind changes the fields of a work kind that are set. A new name is
// written to every project that uses the kind, in the same transaction.
func (s *Store) UpdateWorkKind(ctx context.Context, id string, in model.UpdateWorkKindInput) (*model.WorkKind, error) {
	var out *model.WorkKind
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		k, err := workKindByID(tx, id)
		if err != nil {
			return err
		}
		next := model.CreateWorkKindInput{Name: k.Name, Color: k.Color, Description: k.Description,
			RefineInstructions: k.RefineInstructions, AgentInstructions: k.AgentInstructions, SkipAutoStart: k.SkipAutoStart}
		for dst, src := range map[*string]*string{&next.Name: in.Name, &next.Color: in.Color, &next.Description: in.Description,
			&next.RefineInstructions: in.RefineInstructions, &next.AgentInstructions: in.AgentInstructions} {
			if src != nil {
				*dst = *src
			}
		}
		if in.SkipAutoStart != nil {
			next.SkipAutoStart = *in.SkipAutoStart
		}
		if next, err = model.NormalizeWorkKind(next); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
		}
		if err := ensureWorkKindNameFree(tx, k.ID, next.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE work_kinds SET name = ?, color = ?, description = ?, refine_instructions = ?, agent_instructions = ?, skip_auto_start = ?, updated_at = ? WHERE id = ?`,
			next.Name, next.Color, next.Description, next.RefineInstructions, next.AgentInstructions, next.SkipAutoStart, nowString(), k.ID); err != nil {
			return fmt.Errorf("update work kind: %w", err)
		}
		if next.Name != k.Name {
			if err := rewriteProjectWorkKinds(tx, k.Name, next.Name); err != nil {
				return err
			}
		}
		out, err = workKindByID(tx, k.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteWorkKind deletes a work kind and removes it from every project that
// used it. The projects' labels stay.
func (s *Store) DeleteWorkKind(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		k, err := workKindByID(tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM work_kinds WHERE id = ?`, k.ID); err != nil {
			return fmt.Errorf("delete work kind: %w", err)
		}
		return rewriteProjectWorkKinds(tx, k.Name, "")
	})
}

// rewriteProjectWorkKinds renames from to to in every project's work_kinds,
// or removes it when to is empty.
func rewriteProjectWorkKinds(tx *sql.Tx, from, to string) error {
	type row struct{ id, kinds string }
	rows, err := queryAll(tx, `SELECT id, work_kinds FROM projects WHERE work_kinds <> '[]'`, func(r rowScanner) (*row, error) {
		var x row
		return &x, r.Scan(&x.id, &x.kinds)
	})
	if err != nil {
		return fmt.Errorf("read project work kinds: %w", err)
	}
	for _, r := range rows {
		names, err := decodeWorkKinds(r.kinds)
		if err != nil {
			return err
		}
		next := make([]string, 0, len(names))
		changed := false
		for _, n := range names {
			if !strings.EqualFold(n, from) {
				next = append(next, n)
				continue
			}
			changed = true
			if to != "" {
				next = append(next, to)
			}
		}
		if !changed {
			continue
		}
		b, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE projects SET work_kinds = ?, updated_at = ? WHERE id = ?`, string(b), nowString(), r.id); err != nil {
			return fmt.Errorf("update project work kinds: %w", err)
		}
	}
	return nil
}

func decodeWorkKinds(s string) ([]string, error) {
	var names []string
	if err := json.Unmarshal([]byte(s), &names); err != nil {
		return nil, fmt.Errorf("decode work_kinds %q: %w", s, err)
	}
	if names == nil {
		names = []string{}
	}
	return names, nil
}

// normalizeProjectWorkKindsTx returns names as the defined kinds spell them,
// without duplicates, and ErrInvalid for a name no kind has.
func normalizeProjectWorkKindsTx(tx *sql.Tx, names []string) ([]string, error) {
	kinds, err := listWorkKindsTx(tx)
	if err != nil {
		return nil, err
	}
	out := []string{}
	for _, n := range names {
		n = strings.TrimSpace(n)
		if n == "" {
			continue
		}
		var found string
		for _, k := range kinds {
			if strings.EqualFold(k.Name, n) {
				found = k.Name
				break
			}
		}
		if found == "" {
			return nil, fmt.Errorf("%w: work kind %q does not exist", ErrInvalid, n)
		}
		dup := false
		for _, x := range out {
			dup = dup || x == found
		}
		if !dup {
			out = append(out, found)
		}
	}
	return out, nil
}

// setProjectWorkKindsTx stores the project's list after checking it.
func setProjectWorkKindsTx(tx *sql.Tx, projectID string, names []string) error {
	names, err := normalizeProjectWorkKindsTx(tx, names)
	if err != nil {
		return err
	}
	b, err := json.Marshal(names)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE projects SET work_kinds = ? WHERE id = ?`, string(b), projectID)
	return err
}

// projectWorkKindsTx returns the definitions of the kinds the project uses,
// in the project's order.
func projectWorkKindsTx(tx *sql.Tx, projectID string) ([]model.WorkKind, error) {
	var raw string
	if err := tx.QueryRow(`SELECT work_kinds FROM projects WHERE id = ?`, projectID).Scan(&raw); err != nil {
		return nil, notFoundIfNoRows(err, "project "+projectID)
	}
	return workKindsNamedTx(tx, raw)
}

func workKindsNamedTx(tx *sql.Tx, raw string) ([]model.WorkKind, error) {
	names, err := decodeWorkKinds(raw)
	if err != nil || len(names) == 0 {
		return nil, err
	}
	all, err := listWorkKindsTx(tx)
	if err != nil {
		return nil, err
	}
	var out []model.WorkKind
	for _, n := range names {
		for _, k := range all {
			if strings.EqualFold(k.Name, n) {
				out = append(out, k)
			}
		}
	}
	return out, nil
}

func taskLabelNamesTx(tx *sql.Tx, taskID string) ([]string, error) {
	names, err := queryAll(tx, `SELECT l.name FROM task_labels tl JOIN labels l ON l.id = tl.label_id WHERE tl.task_id = ? ORDER BY lower(l.name)`,
		func(r rowScanner) (*string, error) {
			var s string
			return &s, r.Scan(&s)
		}, taskID)
	if err != nil {
		return nil, fmt.Errorf("read task labels: %w", err)
	}
	return names, nil
}

// agentWorkKindInstructionsTx returns the agent instructions of the task's
// work kinds, given the project's work_kinds column.
func agentWorkKindInstructionsTx(tx *sql.Tx, projectKinds, taskID string) (string, error) {
	kinds, err := workKindsNamedTx(tx, projectKinds)
	if err != nil || len(kinds) == 0 {
		return "", err
	}
	labels, err := taskLabelNamesTx(tx, taskID)
	if err != nil {
		return "", err
	}
	names := make([]string, len(kinds))
	for i, k := range kinds {
		names[i] = k.Name
	}
	return model.AgentWorkKindInstructions(kinds, names, labels), nil
}

// refineWorkKindsTx returns the project's kinds as the refine prompt shows
// them, marking those whose label the task has.
func refineWorkKindsTx(tx *sql.Tx, projectID, taskID string) ([]model.RefineWorkKind, error) {
	kinds, err := projectWorkKindsTx(tx, projectID)
	if err != nil || len(kinds) == 0 {
		return nil, err
	}
	labels, err := taskLabelNamesTx(tx, taskID)
	if err != nil {
		return nil, err
	}
	out := make([]model.RefineWorkKind, len(kinds))
	for i, k := range kinds {
		onTask := false
		for _, l := range labels {
			onTask = onTask || strings.EqualFold(l, k.Name)
		}
		out[i] = model.RefineWorkKind{Name: k.Name, Description: k.Description, Instructions: k.RefineInstructions, OnTask: onTask}
	}
	return out, nil
}

// refineLabelTx resolves a label refine proposed for a task of the project: a
// fixed kind label, or one of the project's work kinds. ok is false for any
// other name, which is dropped.
func refineLabelTx(tx *sql.Tx, projectID, name string) (model.RefineLabel, bool, error) {
	if l, ok := model.RefineLabelNamed(name); ok {
		return l, true, nil
	}
	name = strings.TrimSpace(name)
	if name == "" {
		return model.RefineLabel{}, false, nil
	}
	kinds, err := projectWorkKindsTx(tx, projectID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return model.RefineLabel{}, false, nil
		}
		return model.RefineLabel{}, false, err
	}
	for _, k := range kinds {
		if strings.EqualFold(k.Name, name) {
			return model.RefineLabel{Name: k.Name, Color: k.Color, Description: k.Description}, true, nil
		}
	}
	return model.RefineLabel{}, false, nil
}
