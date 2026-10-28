package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/fuda/internal/model"
)

const settingRefineModel = "refine_model"

// RefineModel returns the server-wide refine model, or "" when none is set
// and the Claude Code default applies.
func (s *Store) RefineModel(ctx context.Context) (string, error) {
	var value string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingRefineModel).Scan(&value)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		return err
	})
	if err != nil {
		return "", fmt.Errorf("read refine model: %w", err)
	}
	return value, nil
}

// SetRefineModel stores the refine model. An empty value deletes the row so
// that "unset" has a single representation.
func (s *Store) SetRefineModel(ctx context.Context, actor, value string) error {
	value, err := model.NormalizeRefineModel(value)
	if err != nil {
		return fmt.Errorf("%w: %s", ErrInvalid, err.Error())
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if value == "" {
			_, err := tx.Exec(`DELETE FROM settings WHERE key = ?`, settingRefineModel)
			return err
		}
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingRefineModel, value, actor, nowString())
		return err
	})
}
