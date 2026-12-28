package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/ksoichiro/milepost/internal/model"
)

// AddAgentMessage stores a message to a session until its host takes it. The
// caller chooses the ID, which also orders the messages.
func (s *Store) AddAgentMessage(ctx context.Context, m model.AgentMessage) error {
	images, err := json.Marshal(append([]string{}, m.ImageIDs...))
	if err != nil {
		return err
	}
	return s.withTx(ctx, func(tx *sql.Tx) error {
		a, err := agentSessionByID(tx, m.SessionID)
		if err != nil {
			return err
		}
		if err := refuseRevokedTx(tx, a.RunnerID); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO agent_messages (id, session_id, text, images, created_at) VALUES (?, ?, ?, ?, ?)`,
			m.ID, m.SessionID, m.Text, string(images), nowString()); err != nil {
			return fmt.Errorf("store agent message: %w", err)
		}
		return nil
	})
}

// OpenAgentMessages returns the messages a session's host has not taken yet, in
// the order they were sent.
func (s *Store) OpenAgentMessages(ctx context.Context, sessionID string) ([]model.AgentMessage, error) {
	var out []model.AgentMessage
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		if _, err := agentSessionByID(tx, sessionID); err != nil {
			return err
		}
		var err error
		out, err = queryAll(tx, `SELECT id, session_id, text, images, created_at FROM agent_messages
			WHERE session_id = ? AND closed_at IS NULL ORDER BY id`, func(r rowScanner) (*model.AgentMessage, error) {
			var m model.AgentMessage
			var images, created string
			if err := r.Scan(&m.ID, &m.SessionID, &m.Text, &images, &created); err != nil {
				return nil, err
			}
			if err := json.Unmarshal([]byte(images), &m.ImageIDs); err != nil {
				return nil, err
			}
			var err error
			m.CreatedAt, err = parseTime(created)
			return &m, err
		}, sessionID)
		return err
	})
	return out, err
}

// SessionsWithOpenMessages returns the sessions that have messages to deliver.
func (s *Store) SessionsWithOpenMessages(ctx context.Context) ([]string, error) {
	var out []string
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = queryAll(tx, `SELECT DISTINCT session_id FROM agent_messages WHERE closed_at IS NULL ORDER BY session_id`,
			func(r rowScanner) (*string, error) { var id string; return &id, r.Scan(&id) })
		return err
	})
	return out, err
}

// CloseAgentMessage records what became of a message. It reports false when the
// message is unknown or that was known already. A host that took a withdrawn
// message after all is believed.
func (s *Store) CloseAgentMessage(ctx context.Context, sessionID, id, outcome, note string) (bool, error) {
	var closed bool
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		// Its text is in the events of the session once it was delivered, and of
		// no use once it was withdrawn.
		res, err := tx.Exec(`UPDATE agent_messages SET closed_at = ?, outcome = ?, note = ?,
			text = CASE WHEN ? = 'failed' THEN text ELSE '' END, images = '[]'
			WHERE id = ? AND session_id = ? AND (closed_at IS NULL OR (outcome = 'withdrawn' AND ? = 'delivered'))`,
			nowString(), outcome, note, outcome, id, sessionID, outcome)
		if err != nil {
			return fmt.Errorf("close agent message: %w", err)
		}
		n, err := res.RowsAffected()
		closed = n > 0
		return err
	})
	return closed, err
}

const sessionFinishedNote = "The session was finished"

// withdrawMessagesTx gives up the messages of a session that is over.
func withdrawMessagesTx(tx *sql.Tx, sessionID, note string) error {
	if _, err := tx.Exec(`UPDATE agent_messages SET closed_at = ?, outcome = 'withdrawn', note = ?, text = '', images = '[]'
		WHERE session_id = ? AND closed_at IS NULL`, nowString(), note, sessionID); err != nil {
		return fmt.Errorf("withdraw agent messages: %w", err)
	}
	return nil
}
