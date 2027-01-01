-- +goose Up
-- agent_events is most of the database, and two queries over many sessions
-- read its payloads. A migration that rebuilds the table drops these indexes
-- and has to create them again.
-- The rejected rate limit check looks for one rare type in every session.
CREATE INDEX idx_agent_events_rate_limit ON agent_events(session_id, created_at) WHERE type = 'rate_limit_event';
-- The chat list takes each chat's last event time, which is stored after the
-- payload in the row.
CREATE INDEX idx_agent_events_session_created ON agent_events(session_id, created_at);

-- +goose Down
DROP INDEX idx_agent_events_session_created;
DROP INDEX idx_agent_events_rate_limit;
