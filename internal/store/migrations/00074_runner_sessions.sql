-- +goose Up
-- One row per launch of an agent session on a Remote Runner. Only the hash of
-- the token is kept. A row stays after its token ended, so that a host that
-- comes back late hears that its session is over and not that it is unknown.
CREATE TABLE runner_session_tokens (
    token_hash TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    runner_id  TEXT NOT NULL,
    created_at TEXT NOT NULL,
    ended_at   TEXT
);
CREATE INDEX runner_session_tokens_session ON runner_session_tokens(session_id);

-- The largest event number a host on a runner has in its spool. The server
-- cannot read that file, and numbers its own events after it.
ALTER TABLE agent_sessions ADD COLUMN spool_seq INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN spool_seq;
DROP TABLE runner_session_tokens;
