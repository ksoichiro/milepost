package store

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/oklog/ulid/v2"
	"github.com/pressly/goose/v3"

	"github.com/ksoichiro/milepost/internal/model"
	"github.com/ksoichiro/milepost/internal/rank"
)

// goMigrations are the migrations that need Go, numbered in the same sequence
// as the SQL files in migrations/.
var goMigrations = []*goose.Migration{
	// No down: the added statuses may hold tasks by then, and deleting them
	// would lose which tasks were waiting.
	goose.NewGoMigration(10, &goose.GoFunc{RunTx: addWaitingStatuses}, nil),
}

// addWaitingStatuses gives every existing project the Waiting status that new
// projects get, placed in front of the first finished status. Fractional ranks
// need Go to compute, hence not an SQL migration. A project that already has a
// status named Waiting keeps it as it is: the owner made that one on purpose
// and can change its category in the settings.
func addWaitingStatuses(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, `SELECT id FROM projects ORDER BY id`)
	if err != nil {
		return fmt.Errorf("list projects: %w", err)
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			_ = rows.Close()
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}

	now := nowString()
	for _, pid := range ids {
		var n int
		if err := tx.QueryRowContext(ctx,
			`SELECT COUNT(*) FROM statuses WHERE project_id = ? AND (category = ? OR name = 'Waiting')`,
			pid, string(model.CategoryWaiting)).Scan(&n); err != nil {
			return err
		}
		if n > 0 {
			continue
		}
		var next, prev sql.NullString
		if err := tx.QueryRowContext(ctx,
			`SELECT MIN(rank) FROM statuses WHERE project_id = ? AND category IN ('done', 'canceled')`,
			pid).Scan(&next); err != nil {
			return err
		}
		if next.Valid {
			err = tx.QueryRowContext(ctx,
				`SELECT MAX(rank) FROM statuses WHERE project_id = ? AND rank < ?`, pid, next.String).Scan(&prev)
		} else {
			err = tx.QueryRowContext(ctx,
				`SELECT MAX(rank) FROM statuses WHERE project_id = ?`, pid).Scan(&prev)
		}
		if err != nil {
			return err
		}
		r, err := rank.Between(prev.String, next.String)
		if err != nil {
			return fmt.Errorf("rank waiting status: %w", err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO statuses (id, project_id, name, category, rank, is_default, created_at, updated_at) VALUES (?, ?, 'Waiting', ?, ?, 0, ?, ?)`,
			ulid.Make().String(), pid, string(model.CategoryWaiting), r, now, now); err != nil {
			return fmt.Errorf("insert waiting status: %w", err)
		}
	}
	return nil
}
