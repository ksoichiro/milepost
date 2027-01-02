-- +goose Up
-- Terminals opened from the web UI. What is typed and printed is never stored:
-- it can hold secrets. The token of a terminal's host is kept as a hash.
CREATE TABLE terminals (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    session_id TEXT REFERENCES agent_sessions(id) ON DELETE CASCADE,
    runner_id  TEXT NOT NULL,
    dir        TEXT NOT NULL,
    state      TEXT NOT NULL CHECK (state IN ('starting', 'running', 'ended')),
    token_hash TEXT NOT NULL DEFAULT '',
    exit_code  INTEGER,
    end_reason TEXT NOT NULL DEFAULT '',
    created_by TEXT NOT NULL,
    created_at TEXT NOT NULL,
    ended_at   TEXT
);
CREATE INDEX terminals_open ON terminals (state) WHERE state <> 'ended';

-- +goose Down
DROP TABLE terminals;
