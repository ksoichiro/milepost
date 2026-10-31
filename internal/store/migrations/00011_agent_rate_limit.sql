-- +goose Up
-- The newest rate_limit_info claude reported on a session, as JSON, when it
-- arrived and the seq of the event it came from. Allowed events are kept here
-- instead of in agent_events, so the seq stops a resent event from replacing
-- a newer value.
ALTER TABLE agent_sessions ADD COLUMN rate_limit TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN rate_limit_at TEXT NOT NULL DEFAULT '';
ALTER TABLE agent_sessions ADD COLUMN rate_limit_seq INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN rate_limit_seq;
ALTER TABLE agent_sessions DROP COLUMN rate_limit_at;
ALTER TABLE agent_sessions DROP COLUMN rate_limit;
