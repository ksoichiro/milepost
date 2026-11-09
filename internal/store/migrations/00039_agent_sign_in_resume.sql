-- +goose Up
-- agent_sessions.resume_kind: why resume_at is set, usage_limit or sign_in
-- (empty while no resume is pending). A row from before this column that has a
-- resume_at is a usage limit one, which is what the readers assume for empty.
-- agent_sessions.sign_in_since: when the first sign-in failure of the current
-- run of them was seen (RFC 3339, empty when none). It bounds the retries in
-- time, since they do not count in resume_count.
ALTER TABLE agent_sessions ADD COLUMN resume_kind TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN sign_in_since TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN sign_in_since;
ALTER TABLE agent_sessions DROP COLUMN resume_kind;
