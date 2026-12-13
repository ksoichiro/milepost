package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"

	"github.com/ksoichiro/milepost/internal/model"
)

// OmittedNote replaces the long text of an event once the retention period of
// its session has passed. The web UI compares text against this exact string,
// so change both together.
const OmittedNote = "[omitted after the retention period]"

// omitOver is the length in bytes up to which a string is kept. Short values
// stay readable and are not worth a rewrite.
const omitOver = 512

// OmitResult is what one OmitOldAgentEvents run did.
type OmitResult struct {
	Sessions   int
	Events     int
	FreedBytes int64
}

// OmitOldAgentEvents replaces the long text in the events of sessions that
// stopped, failed or finished more than retention before now (design:
// 2026-12-09-fuda-agent-events-retention-design.md). Rows, JSON structure and
// the keys the store reads stay, so badges, approval counts and rewinds still
// work. A retention of 0 or less does nothing. A session is looked at again
// only when it ended again after the last run.
func (s *Store) OmitOldAgentEvents(ctx context.Context, now time.Time, retention time.Duration) (OmitResult, error) {
	var res OmitResult
	if retention <= 0 {
		return res, nil
	}
	cutoff := formatTime(now.Add(-retention))
	var ids []string
	err := s.readTx(ctx, func(tx *sql.Tx) error {
		rows, err := tx.Query(`SELECT id FROM agent_sessions
			WHERE state IN (?, ?, ?)
			  AND COALESCE(finished_at, updated_at) < ?
			  AND (events_omitted_at IS NULL OR events_omitted_at < COALESCE(finished_at, updated_at))`,
			string(model.AgentStopped), string(model.AgentFailed), string(model.AgentFinished), cutoff)
		if err != nil {
			return err
		}
		defer func() { _ = rows.Close() }()
		for rows.Next() {
			var id string
			if err := rows.Scan(&id); err != nil {
				return err
			}
			ids = append(ids, id)
		}
		return rows.Err()
	})
	if err != nil {
		return res, fmt.Errorf("list sessions to omit: %w", err)
	}
	for _, id := range ids {
		if err := ctx.Err(); err != nil {
			return res, err
		}
		events, freed, err := s.omitSessionEvents(ctx, id, now)
		if err != nil {
			return res, fmt.Errorf("omit events of %s: %w", id, err)
		}
		res.Sessions++
		res.Events += events
		res.FreedBytes += freed
	}
	return res, nil
}

func (s *Store) omitSessionEvents(ctx context.Context, sessionID string, now time.Time) (events int, freed int64, err error) {
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		events, freed = 0, 0
		rows, err := tx.Query(`SELECT seq, type, payload FROM agent_events
			WHERE session_id = ? AND type IN ('user', 'assistant', 'host/shell') AND LENGTH(payload) > ?`,
			sessionID, omitOver)
		if err != nil {
			return err
		}
		type change struct {
			seq     int64
			payload []byte
		}
		var changes []change
		for rows.Next() {
			var seq int64
			var typ, payload string
			if err := rows.Scan(&seq, &typ, &payload); err != nil {
				_ = rows.Close()
				return err
			}
			out, ok := omitPayload(typ, []byte(payload))
			if !ok {
				continue
			}
			freed += int64(len(payload) - len(out))
			changes = append(changes, change{seq, out})
		}
		if err := rows.Close(); err != nil {
			return err
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, c := range changes {
			if _, err := tx.Exec(`UPDATE agent_events SET payload = ? WHERE session_id = ? AND seq = ?`,
				string(c.payload), sessionID, c.seq); err != nil {
				return err
			}
		}
		events = len(changes)
		_, err = tx.Exec(`UPDATE agent_sessions SET events_omitted_at = ? WHERE id = ?`, formatTime(now), sessionID)
		return err
	})
	return events, freed, err
}

// omitPayload returns the payload with its long text replaced, and whether
// anything changed. A payload that does not parse is left alone.
func omitPayload(typ string, raw []byte) ([]byte, bool) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	// UseNumber keeps large integers byte-faithful when the line is re-encoded.
	dec.UseNumber()
	var v map[string]any
	if err := dec.Decode(&v); err != nil {
		return raw, false
	}
	changed := false
	if typ == "host/shell" {
		changed = omitKey(v, "output")
	} else {
		if msg, ok := v["message"].(map[string]any); ok {
			if blocks, ok := msg["content"].([]any); ok {
				for _, b := range blocks {
					if block, ok := b.(map[string]any); ok && omitBlock(block) {
						changed = true
					}
				}
			}
		}
		for _, key := range []string{"tool_use_result", "wire_tool_inputs"} {
			if x, ok := v[key]; ok {
				if n, c := omitAll(x); c {
					v[key] = n
					changed = true
				}
			}
		}
	}
	if !changed {
		return raw, false
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	// The default escapes < > & as < and so on, which only grows the row.
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return raw, false
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), true
}

// omitKey replaces m[key] when it is a string over omitOver.
func omitKey(m map[string]any, key string) bool {
	if s, ok := m[key].(string); ok && len(s) > omitOver {
		m[key] = OmittedNote
		return true
	}
	return false
}

// omitBlock handles one message.content block by its type.
func omitBlock(b map[string]any) bool {
	switch b["type"] {
	case "text":
		return omitKey(b, "text")
	case "thinking":
		c := omitKey(b, "thinking")
		if omitKey(b, "signature") {
			c = true
		}
		return c
	case "tool_use":
		if in, ok := b["input"]; ok {
			n, c := omitAll(in)
			b["input"] = n
			return c
		}
	case "tool_result":
		n, c := omitAll(b["content"])
		if c {
			b["content"] = n
		}
		return c
	}
	return false
}

// omitAll replaces every string over omitOver anywhere in v. The keys and the
// shape of objects and arrays stay.
func omitAll(v any) (any, bool) {
	switch x := v.(type) {
	case string:
		if len(x) > omitOver {
			return OmittedNote, true
		}
	case []any:
		changed := false
		for i, e := range x {
			if n, c := omitAll(e); c {
				x[i] = n
				changed = true
			}
		}
		return x, changed
	case map[string]any:
		changed := false
		for k, e := range x {
			if n, c := omitAll(e); c {
				x[k] = n
				changed = true
			}
		}
		return x, changed
	}
	return v, false
}
