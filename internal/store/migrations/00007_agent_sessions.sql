-- +goose Up
CREATE TABLE agent_sessions (
    id                TEXT PRIMARY KEY,
    task_id           TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    claude_session_id TEXT NOT NULL,
    worktree_path     TEXT NOT NULL DEFAULT '',
    branch            TEXT NOT NULL DEFAULT '',
    base_commit       TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    effort            TEXT NOT NULL DEFAULT '',
    permission_mode   TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL,
    state_detail      TEXT NOT NULL DEFAULT '',
    host_pid          INTEGER NOT NULL DEFAULT 0,
    host_seen_at      TEXT,
    actor             TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    finished_at       TEXT
);
CREATE INDEX agent_sessions_task ON agent_sessions (task_id, created_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);

CREATE TABLE agent_events (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    source     TEXT NOT NULL,
    type       TEXT NOT NULL,
    payload    TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (session_id, seq)
);

-- +goose Down
DROP TABLE agent_events;
DROP TABLE agent_sessions;
