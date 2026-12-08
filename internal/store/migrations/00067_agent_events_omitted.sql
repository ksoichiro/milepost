-- +goose Up
-- events_omitted_at is when the long text of the session's events was last
-- replaced under the agent events retention rule. NULL means never.
ALTER TABLE agent_sessions ADD COLUMN events_omitted_at TEXT;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN events_omitted_at;
