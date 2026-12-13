package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
)

type agentSessionKey struct{}

// WithAgentSession records which agent session a request comes from, as sent in
// the X-Milepost-Agent header. The id is unverified: it only ever narrows what the
// request may do, and an unknown id restricts nothing.
func WithAgentSession(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, agentSessionKey{}, sessionID)
}

func agentSessionFrom(ctx context.Context) string {
	id, _ := ctx.Value(agentSessionKey{}).(string)
	return id
}

// guardChatEdit applies the two rules of a chat about a task to an edit of that
// task. It is a no-op for every other caller, so owner edits, other tasks,
// plain chats, task sessions and unknown ids pass untouched. It lives outside
// updateTaskTx so Refine's Apply, which calls that directly, is not held to it.
func guardChatEdit(ctx context.Context, tx *sql.Tx, id model.DisplayID, in model.UpdateTaskInput) error {
	sid := agentSessionFrom(ctx)
	if sid == "" {
		return nil
	}
	var subject sql.NullString
	err := tx.QueryRow(`SELECT subject_task_id FROM agent_sessions WHERE id = ? AND kind = 'chat'`, sid).Scan(&subject)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && !subject.Valid) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read agent session: %w", err)
	}
	cur, err := taskByDisplayID(tx, id)
	if err != nil {
		return err
	}
	if cur.ID != subject.String {
		return nil
	}
	if in.Status != nil {
		st, err := resolveStatus(tx, cur.ProjectID, *in.Status)
		if err != nil {
			return err
		}
		if st.Category == model.CategoryInProgress {
			return fmt.Errorf("%w: A chat about a task cannot start work on it", ErrInvalid)
		}
	}
	if in.Title == nil && in.Body == nil && !in.ClearBody {
		return nil
	}
	// Only the newest refinement counts. An auto-applied result still waiting
	// for review has applied_at set and does not block.
	var state string
	var applied, dismissed sql.NullString
	err = tx.QueryRow(`SELECT state, applied_at, dismissed_at FROM refinements
		WHERE task_id = ? ORDER BY started_at DESC, id DESC LIMIT 1`, cur.ID).Scan(&state, &applied, &dismissed)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read refinement: %w", err)
	}
	if state == string(model.RefinementRunning) ||
		(state == string(model.RefinementSucceeded) && !applied.Valid && !dismissed.Valid) {
		return fmt.Errorf("%w: A Refine proposal is pending for this task", ErrConflict)
	}
	return nil
}
