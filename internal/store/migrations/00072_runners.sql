-- +goose Up
-- A runner is a machine that runs claude, codex, git and gh for this server.
-- The row 'local' is the server's own machine. token_hash is null for it and
-- for a runner that was added but has not registered yet.
CREATE TABLE runners (
    id           TEXT PRIMARY KEY,
    name         TEXT NOT NULL,
    token_hash   TEXT,
    enabled      INTEGER NOT NULL DEFAULT 1,
    protocol     INTEGER NOT NULL DEFAULT 0,
    version      TEXT NOT NULL DEFAULT '',
    os           TEXT NOT NULL DEFAULT '',
    arch         TEXT NOT NULL DEFAULT '',
    instance_id  TEXT NOT NULL DEFAULT '',
    capabilities TEXT NOT NULL DEFAULT '{}',
    previews     TEXT NOT NULL DEFAULT '[]',
    last_seen_at TEXT,
    created_at   TEXT NOT NULL,
    revoked_at   TEXT
);
-- A revoked runner keeps its row for the lists and jobs that name it, so its
-- name must be free for a replacement machine.
CREATE UNIQUE INDEX idx_runners_name ON runners(name COLLATE NOCASE) WHERE revoked_at IS NULL;
CREATE UNIQUE INDEX idx_runners_token ON runners(token_hash) WHERE token_hash IS NOT NULL;
INSERT INTO runners (id, name, created_at) VALUES ('local', 'local', strftime('%Y-%m-%dT%H:%M:%f000000Z', 'now'));

CREATE TABLE runner_enrollments (
    code_hash  TEXT PRIMARY KEY,
    runner_id  TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    expires_at TEXT NOT NULL,
    used_at    TEXT,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_runner_enrollments_runner ON runner_enrollments(runner_id);

-- The runners of a project in priority order. repo_path is empty for 'local',
-- whose path is projects.repo_path. path_check is the JSON of the last check
-- and names the path it was made for.
CREATE TABLE project_runners (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    runner_id  TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    position   INTEGER NOT NULL,
    repo_path  TEXT NOT NULL DEFAULT '',
    path_check TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (project_id, runner_id)
);
CREATE INDEX idx_project_runners_runner ON project_runners(runner_id);

-- lost marks a one-shot job that failed because its runner disappeared: its
-- claim token still opens one late result. released_at is set once the work
-- that owns the job is final; the row is deleted some days after that.
CREATE TABLE runner_jobs (
    id                  TEXT PRIMARY KEY,
    key                 TEXT NOT NULL UNIQUE,
    kind                TEXT NOT NULL,
    class               TEXT NOT NULL,
    repeatable          INTEGER NOT NULL,
    tool                TEXT NOT NULL DEFAULT '',
    needs_path          INTEGER NOT NULL DEFAULT 0,
    project_id          TEXT REFERENCES projects(id) ON DELETE CASCADE,
    pinned_runner_id    TEXT REFERENCES runners(id),
    payload             TEXT NOT NULL DEFAULT '',
    state               TEXT NOT NULL CHECK (state IN ('waiting', 'running', 'succeeded', 'failed', 'canceled')),
    claims              INTEGER NOT NULL DEFAULT 0,
    losses              INTEGER NOT NULL DEFAULT 0,
    runner_id           TEXT REFERENCES runners(id),
    claim_hash          TEXT NOT NULL DEFAULT '',
    lease_until         TEXT,
    lost                INTEGER NOT NULL DEFAULT 0,
    cancel_requested_at TEXT,
    result              TEXT NOT NULL DEFAULT '',
    error               TEXT NOT NULL DEFAULT '',
    created_at          TEXT NOT NULL,
    claimed_at          TEXT,
    finished_at         TEXT,
    released_at         TEXT
);
CREATE INDEX idx_runner_jobs_state ON runner_jobs(state, class, created_at);
CREATE INDEX idx_runner_jobs_released ON runner_jobs(released_at) WHERE released_at IS NOT NULL;

ALTER TABLE agent_sessions ADD COLUMN runner_id TEXT NOT NULL DEFAULT 'local';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN runner_id;
DROP TABLE runner_jobs;
DROP TABLE project_runners;
DROP TABLE runner_enrollments;
DROP TABLE runners;
