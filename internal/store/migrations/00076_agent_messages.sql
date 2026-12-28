-- +goose Up
-- How many heartbeats in a row of the session's Remote Runner did not name its
-- host. Two mean that the host is gone.
ALTER TABLE agent_sessions ADD COLUMN host_missed INTEGER NOT NULL DEFAULT 0;

-- Messages to sessions on a Remote Runner. A message waits here until the host
-- has taken it, which can be long after it was sent. It is open while closed_at
-- is NULL. outcome then says what became of it: delivered, withdrawn or failed.
CREATE TABLE agent_messages (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    text       TEXT NOT NULL,
    images     TEXT NOT NULL DEFAULT '[]',
    created_at TEXT NOT NULL,
    closed_at  TEXT,
    outcome    TEXT NOT NULL DEFAULT '',
    note       TEXT NOT NULL DEFAULT ''
);
CREATE INDEX agent_messages_open ON agent_messages (session_id, id) WHERE closed_at IS NULL;

-- +goose Down
DROP TABLE agent_messages;
ALTER TABLE agent_sessions DROP COLUMN host_missed;
