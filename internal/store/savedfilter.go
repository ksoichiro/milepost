package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

const savedFilterCols = `id, name, query, text, judge, created_at, updated_at`

func scanSavedFilter(r rowScanner) (*model.SavedFilter, error) {
	var f model.SavedFilter
	var created, updated string
	if err := r.Scan(&f.ID, &f.Name, &f.Query, &f.Text, &f.Judge, &created, &updated); err != nil {
		return nil, err
	}
	var err error
	if f.CreatedAt, f.UpdatedAt, err = parseTimes(created, updated); err != nil {
		return nil, err
	}
	return &f, nil
}

func listSavedFiltersTx(tx *sql.Tx) ([]model.SavedFilter, error) {
	out, err := queryAll(tx, `SELECT `+savedFilterCols+` FROM saved_filters ORDER BY lower(name), id`, scanSavedFilter)
	if err != nil {
		return nil, fmt.Errorf("list saved filters: %w", err)
	}
	if out == nil {
		out = []model.SavedFilter{}
	}
	return out, nil
}

// ListSavedFilters returns the saved filters by name.
func (s *Store) ListSavedFilters(ctx context.Context) ([]model.SavedFilter, error) {
	var out []model.SavedFilter
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = listSavedFiltersTx(tx)
		return err
	})
	return out, err
}

func savedFilterByID(tx *sql.Tx, id string) (*model.SavedFilter, error) {
	f, err := scanSavedFilter(tx.QueryRow(`SELECT `+savedFilterCols+` FROM saved_filters WHERE id = ?`, id))
	if err != nil {
		return nil, notFoundIfNoRows(err, "saved filter "+id)
	}
	return f, nil
}

func ensureSavedFilterNameFree(tx *sql.Tx, selfID, name string) error {
	var n int
	if err := tx.QueryRow(`SELECT COUNT(*) FROM saved_filters WHERE lower(name) = lower(?) AND id <> ?`, name, selfID).Scan(&n); err != nil {
		return err
	}
	if n > 0 {
		return fmt.Errorf("%w: saved filter %q already exists", ErrConflict, name)
	}
	return nil
}

// CreateSavedFilter saves a named filter query.
func (s *Store) CreateSavedFilter(ctx context.Context, in model.CreateSavedFilterInput) (*model.SavedFilter, error) {
	in, err := model.NormalizeSavedFilter(in)
	if err != nil {
		return nil, fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	var out *model.SavedFilter
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		if err := ensureSavedFilterNameFree(tx, "", in.Name); err != nil {
			return err
		}
		id, now := ulid.Make().String(), nowString()
		if _, err := tx.Exec(`INSERT INTO saved_filters (`+savedFilterCols+`) VALUES (?, ?, ?, ?, ?, ?, ?)`,
			id, in.Name, in.Query, in.Text, in.Judge, now, now); err != nil {
			return fmt.Errorf("insert saved filter: %w", err)
		}
		if in.SearchID != "" {
			res, err := tx.Exec(`UPDATE ai_searches SET saved = 1 WHERE id = ?`, in.SearchID)
			if err != nil {
				return fmt.Errorf("mark ai search saved: %w", err)
			}
			if n, _ := res.RowsAffected(); n == 0 {
				return fmt.Errorf("%w: ai search %s", ErrNotFound, in.SearchID)
			}
		}
		out, err = savedFilterByID(tx, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// UpdateSavedFilter changes the name or the query of a saved filter.
func (s *Store) UpdateSavedFilter(ctx context.Context, id string, in model.UpdateSavedFilterInput) (*model.SavedFilter, error) {
	var out *model.SavedFilter
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		f, err := savedFilterByID(tx, id)
		if err != nil {
			return err
		}
		next := model.CreateSavedFilterInput{Name: f.Name, Query: f.Query, Text: f.Text, Judge: f.Judge}
		if in.Name != nil {
			next.Name = *in.Name
		}
		if in.Query != nil {
			next.Query = *in.Query
		}
		if next, err = model.NormalizeSavedFilter(next); err != nil {
			return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
		}
		if err := ensureSavedFilterNameFree(tx, f.ID, next.Name); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE saved_filters SET name = ?, query = ?, updated_at = ? WHERE id = ?`,
			next.Name, next.Query, nowString(), f.ID); err != nil {
			return fmt.Errorf("update saved filter: %w", err)
		}
		out, err = savedFilterByID(tx, f.ID)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// DeleteSavedFilter removes a saved filter.
func (s *Store) DeleteSavedFilter(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		f, err := savedFilterByID(tx, id)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(`DELETE FROM saved_filters WHERE id = ?`, f.ID); err != nil {
			return fmt.Errorf("delete saved filter: %w", err)
		}
		return nil
	})
}
