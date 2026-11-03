-- +goose Up
-- done_at is set when the owner marks a project chat done. It is a record on
-- the chat, not a state, so the chat keeps its place in the list without the
-- "Your turn" badge.
ALTER TABLE agent_sessions ADD COLUMN done_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN done_at;
