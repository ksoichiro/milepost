-- +goose Up
-- Work that runs through the runner queue, until it is final. The key is the
-- kind and ID of the owning row, such as refinement/<id>, and state is what a
-- restarted server needs to go on with it.
CREATE TABLE runner_work (
    key        TEXT PRIMARY KEY,
    state      TEXT NOT NULL,
    created_at TEXT NOT NULL
);

-- Each machine signs in to its own account, so a usage limit is one runner's.
-- The primary key changes, which SQLite can only do with a new table.
CREATE TABLE agent_rate_limit_snapshots_new (
    runner_id   TEXT NOT NULL DEFAULT 'local',
    backend     TEXT NOT NULL,
    rate_limit  TEXT NOT NULL,
    received_at TEXT NOT NULL,
    PRIMARY KEY (runner_id, backend)
);
INSERT INTO agent_rate_limit_snapshots_new (backend, rate_limit, received_at)
    SELECT backend, rate_limit, received_at FROM agent_rate_limit_snapshots;
DROP TABLE agent_rate_limit_snapshots;
ALTER TABLE agent_rate_limit_snapshots_new RENAME TO agent_rate_limit_snapshots;

-- +goose Down
CREATE TABLE agent_rate_limit_snapshots_old (
    backend     TEXT PRIMARY KEY,
    rate_limit  TEXT NOT NULL,
    received_at TEXT NOT NULL
);
INSERT INTO agent_rate_limit_snapshots_old (backend, rate_limit, received_at)
    SELECT backend, rate_limit, received_at FROM agent_rate_limit_snapshots WHERE runner_id = 'local';
DROP TABLE agent_rate_limit_snapshots;
ALTER TABLE agent_rate_limit_snapshots_old RENAME TO agent_rate_limit_snapshots;
DROP TABLE runner_work;
