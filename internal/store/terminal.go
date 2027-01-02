package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/oklog/ulid/v2"

	"github.com/ksoichiro/milepost/internal/model"
)

// ErrTerminalEnded answers the token of a terminal that is over, which is how
// its host learns that it has to stop.
var ErrTerminalEnded = errors.New("this terminal has ended")

const terminalQuery = `SELECT t.id, t.project_id, p.prefix, COALESCE(t.session_id, ''),
	COALESCE((SELECT tp.prefix || '-' || k.number FROM agent_sessions a JOIN tasks k ON k.id = a.task_id JOIN projects tp ON tp.id = k.project_id WHERE a.id = t.session_id), ''),
	t.runner_id, COALESCE(r.name, t.runner_id), t.dir, t.state, t.exit_code, t.end_reason, t.created_at, t.ended_at
	FROM terminals t JOIN projects p ON p.id = t.project_id LEFT JOIN runners r ON r.id = t.runner_id`

func scanTerminal(r rowScanner) (*model.Terminal, error) {
	var t model.Terminal
	var code sql.NullInt64
	var created string
	var ended sql.NullString
	if err := r.Scan(&t.ID, &t.ProjectID, &t.Project, &t.SessionID, &t.TaskID, &t.RunnerID, &t.Runner, &t.Dir, &t.State,
		&code, &t.EndReason, &created, &ended); err != nil {
		return nil, err
	}
	if code.Valid {
		n := int(code.Int64)
		t.ExitCode = &n
	}
	var err error
	if t.CreatedAt, err = time.Parse(timeLayout, created); err != nil {
		return nil, err
	}
	t.EndedAt, err = nullTime(ended)
	return &t, err
}

func terminalTx(tx *sql.Tx, id string) (*model.Terminal, error) {
	t, err := scanTerminal(tx.QueryRow(terminalQuery+` WHERE t.id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, fmt.Errorf("%w: terminal %s", ErrNotFound, id)
	}
	return t, err
}

// CreateTerminal records a terminal that is about to start. It is refused when
// MaxOpenTerminals are open.
func (s *Store) CreateTerminal(ctx context.Context, actor string, in model.TerminalCreate) (*model.Terminal, error) {
	var out *model.Terminal
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var open int
		if err := tx.QueryRow(`SELECT COUNT(*) FROM terminals WHERE state <> 'ended'`).Scan(&open); err != nil {
			return fmt.Errorf("count terminals: %w", err)
		}
		if open >= model.MaxOpenTerminals {
			return fmt.Errorf("%w: %d terminals are open, end one of them first", ErrConflict, open)
		}
		id := ulid.Make().String()
		if _, err := tx.Exec(`INSERT INTO terminals (id, project_id, session_id, runner_id, dir, state, created_by, created_at)
			VALUES (?, ?, NULLIF(?, ''), ?, ?, 'starting', ?, ?)`,
			id, in.ProjectID, in.SessionID, in.RunnerID, in.Dir, actor, formatTime(s.runnerNow())); err != nil {
			return fmt.Errorf("create terminal: %w", err)
		}
		var err error
		out, err = terminalTx(tx, id)
		return err
	})
	return out, err
}

// Terminal returns one terminal.
func (s *Store) Terminal(ctx context.Context, id string) (*model.Terminal, error) {
	var out *model.Terminal
	err := s.readTx(ctx, func(tx *sql.Tx) (err error) {
		out, err = terminalTx(tx, id)
		return err
	})
	return out, err
}

// OpenTerminals returns the terminals that have not ended, oldest first.
func (s *Store) OpenTerminals(ctx context.Context) ([]model.Terminal, error) {
	out := []model.Terminal{}
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		list, err := queryAll(tx, terminalQuery+` WHERE t.state <> 'ended' ORDER BY t.id`, scanTerminal)
		if err != nil {
			return fmt.Errorf("list terminals: %w", err)
		}
		out = append(out, list...)
		return nil
	})
	return out, err
}

func issueTerminalTokenTx(tx *sql.Tx, id string) (string, error) {
	token := newRunnerSecret(model.TerminalTokenPrefix)
	if _, err := tx.Exec(`UPDATE terminals SET token_hash = ? WHERE id = ?`, hashSecret(token), id); err != nil {
		return "", fmt.Errorf("issue terminal token: %w", err)
	}
	return token, nil
}

// IssueTerminalToken gives the host of a terminal that is starting its token.
// Only its hash is stored, so this is the one time it can be read.
func (s *Store) IssueTerminalToken(ctx context.Context, id string) (string, error) {
	var token string
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		t, err := terminalTx(tx, id)
		if err != nil {
			return err
		}
		if t.State != model.TerminalStarting {
			return fmt.Errorf("%w: the terminal is %s", ErrConflict, t.State)
		}
		token, err = issueTerminalTokenTx(tx, id)
		return err
	})
	return token, err
}

// terminalClaimedTx puts a new token into the claim of a terminal.open job. The
// stored job keeps its payload without it. False means that the terminal is not
// waiting for a host any more.
func terminalClaimedTx(tx *sql.Tx, job *model.RunnerClaimedJob) (bool, error) {
	payload := map[string]any{}
	if err := json.Unmarshal(job.Payload, &payload); err != nil {
		return false, fmt.Errorf("read the payload of runner job %s: %w", job.ID, err)
	}
	id, _ := payload["terminal_id"].(string)
	t, err := terminalTx(tx, id)
	if errors.Is(err, ErrNotFound) || (err == nil && t.State != model.TerminalStarting) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if payload["token"], err = issueTerminalTokenTx(tx, id); err != nil {
		return false, err
	}
	job.Payload, err = json.Marshal(payload)
	return err == nil, err
}

// TerminalByToken returns the ID of the terminal of a token. With
// ErrTerminalEnded the ID is returned too. An unknown token is ErrNotFound.
func (s *Store) TerminalByToken(ctx context.Context, token string) (string, error) {
	var id, state string
	err := s.db.QueryRowContext(ctx, `SELECT id, state FROM terminals WHERE token_hash = ?`, hashSecret(token)).Scan(&id, &state)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", fmt.Errorf("%w: terminal token", ErrNotFound)
	case err != nil:
		return "", fmt.Errorf("look up terminal token: %w", err)
	case state == model.TerminalEnded:
		return id, ErrTerminalEnded
	}
	return id, nil
}

// StartedTerminal records that the host of a terminal has asked for work.
func (s *Store) StartedTerminal(ctx context.Context, id string) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE terminals SET state = 'running' WHERE id = ? AND state = 'starting'`, id); err != nil {
			return fmt.Errorf("start terminal: %w", err)
		}
		return nil
	})
}

// EndTerminal closes a terminal and its token. code is nil when it is not known
// how the shell ended. The first end wins, a later one changes nothing.
func (s *Store) EndTerminal(ctx context.Context, id, reason string, code *int) (*model.Terminal, error) {
	var out *model.Terminal
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`UPDATE terminals SET state = 'ended', end_reason = ?, exit_code = ?, ended_at = ? WHERE id = ? AND state <> 'ended'`,
			reason, code, formatTime(s.runnerNow()), id); err != nil {
			return fmt.Errorf("end terminal: %w", err)
		}
		var err error
		out, err = terminalTx(tx, id)
		return err
	})
	return out, err
}

func (s *Store) endRunnerTerminalsTx(tx *sql.Tx, runnerID, reason string) error {
	if _, err := tx.Exec(`UPDATE terminals SET state = 'ended', end_reason = ?, ended_at = ? WHERE runner_id = ? AND state <> 'ended'`,
		reason, formatTime(s.runnerNow()), runnerID); err != nil {
		return fmt.Errorf("end the runner's terminals: %w", err)
	}
	return nil
}

// PruneTerminals deletes the rows of terminals that ended before cutoff.
func (s *Store) PruneTerminals(ctx context.Context, cutoff time.Time) error {
	return s.withTx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`DELETE FROM terminals WHERE state = 'ended' AND ended_at < ?`, formatTime(cutoff)); err != nil {
			return fmt.Errorf("prune terminals: %w", err)
		}
		return nil
	})
}
