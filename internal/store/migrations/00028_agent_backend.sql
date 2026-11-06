-- +goose Up
-- The CLI that runs the session: claude or codex. claude_session_id holds that
-- CLI's conversation ID, which for Codex is the thread ID and is only known
-- once the thread started, so it is empty until then.
ALTER TABLE agent_sessions ADD COLUMN backend TEXT NOT NULL DEFAULT 'claude';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN backend;
