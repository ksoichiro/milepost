-- +goose Up
-- The plan usage read straight from a CLI by the usage refresh, one row per
-- backend. It is not tied to a session: no session may have run for hours. The
-- newer of this and the sessions' own rate_limit wins when usage is read.
CREATE TABLE agent_rate_limit_snapshots (
    backend     TEXT PRIMARY KEY,
    rate_limit  TEXT NOT NULL,
    received_at TEXT NOT NULL
);

-- +goose Down
DROP TABLE agent_rate_limit_snapshots;
