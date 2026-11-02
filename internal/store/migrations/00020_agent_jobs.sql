-- +goose Up
-- agent_jobs: background work started on a task (finishing it: merging its
-- pull requests and moving it to a status). request and result are JSON
-- objects so a job kind can grow fields without a migration.
CREATE TABLE agent_jobs (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind        TEXT NOT NULL,
    state       TEXT NOT NULL,
    actor       TEXT NOT NULL,
    request     TEXT NOT NULL DEFAULT '{}',
    result      TEXT NOT NULL DEFAULT '{}',
    created_at  TEXT NOT NULL,
    finished_at TEXT
);
CREATE INDEX agent_jobs_task ON agent_jobs (task_id, created_at);

-- +goose Down
DROP INDEX agent_jobs_task;
DROP TABLE agent_jobs;
