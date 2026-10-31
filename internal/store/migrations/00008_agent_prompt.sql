-- +goose Up
-- The first message of a session, sent by the host when it starts a new
-- conversation. Kept after use so a host that dies before claude answers can
-- send it again.
ALTER TABLE agent_sessions ADD COLUMN prompt TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN prompt;
