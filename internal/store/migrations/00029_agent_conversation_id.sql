-- +goose Up
-- The column holds the conversation ID of whichever CLI runs the session
-- (backend), so it no longer carries the name of one of them.
ALTER TABLE agent_sessions RENAME COLUMN claude_session_id TO conversation_id;

-- +goose Down
ALTER TABLE agent_sessions RENAME COLUMN conversation_id TO claude_session_id;
