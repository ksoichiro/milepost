package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strconv"

	"github.com/ksoichiro/fuda/internal/model"
)

const (
	settingRefineModel   = "refine_model"
	settingPRWatchMinute = "pr_watch_minutes"
)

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

func prWatchMinutesTx(tx *sql.Tx) (int, error) {
	var value string
	err := tx.QueryRow(`SELECT value FROM settings WHERE key = ?`, settingPRWatchMinute).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return model.DefaultPRWatchMinutes, nil
	}
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(value)
	if err != nil {
		return 0, fmt.Errorf("parse %s %q: %w", settingPRWatchMinute, value, err)
	}
	return n, nil
}

// PRWatchMinutes returns how long a linked pull request is watched, in
// minutes. 0 turns watching off.
func (s *Store) PRWatchMinutes(ctx context.Context) (int, error) {
	var n int
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		n, err = prWatchMinutesTx(tx)
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("read pr watch minutes: %w", err)
	}
	return n, nil
}

// SetPRWatchMinutes stores the watch duration (0 to MaxPRWatchMinutes).
func (s *Store) SetPRWatchMinutes(ctx context.Context, actor string, minutes int) error {
	if minutes < 0 || minutes > model.MaxPRWatchMinutes {
		return fmt.Errorf("%w: pr watch minutes must be between 0 and %d", ErrInvalid, model.MaxPRWatchMinutes)
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO settings (key, value, updated_by, updated_at) VALUES (?, ?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
			settingPRWatchMinute, strconv.Itoa(minutes), actor, nowString())
		return err
	})
}
