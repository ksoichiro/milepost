-- +goose Up
-- When the server resumes a session that stopped on the usage limit (RFC 3339,
-- empty when none is pending) and how many automatic resumes happened since
-- the last turn that ended without an error.
ALTER TABLE agent_sessions ADD COLUMN resume_at TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN resume_count INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN resume_count;
ALTER TABLE agent_sessions DROP COLUMN resume_at;
