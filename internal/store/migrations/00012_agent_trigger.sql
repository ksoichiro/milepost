-- +goose Up
-- Who started the session: 'manual' (the owner) or 'schedule' (the auto-start
-- scheduler). Stored so the scheduler finds its own starts after a restart.
-- The column is not called "trigger" because that is an SQLite keyword.
ALTER TABLE agent_sessions ADD COLUMN start_trigger TEXT NOT NULL DEFAULT 'manual';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN start_trigger;
