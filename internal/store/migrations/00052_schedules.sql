-- +goose Up
-- A schedule creates a task from a template task on a cron expression. The
-- template is an ordinary task row that every listing leaves out; deleting it
-- deletes the schedule. handled_until is the last slot already dealt with, so
-- a restart or an edit never fires a slot twice.
CREATE TABLE schedules (
    id               TEXT PRIMARY KEY,
    project_id       TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    template_task_id TEXT NOT NULL UNIQUE REFERENCES tasks(id) ON DELETE CASCADE,
    cron             TEXT NOT NULL,
    status_id        TEXT REFERENCES statuses(id),
    enabled          INTEGER NOT NULL DEFAULT 1,
    skip_if_open     INTEGER NOT NULL DEFAULT 0,
    handled_until    TEXT NOT NULL,
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

-- One row per generated task. The task keeps no link back once it is deleted
-- (cascade), and the slot is what skip_if_open and the task view read.
CREATE TABLE schedule_runs (
    task_id     TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    schedule_id TEXT NOT NULL REFERENCES schedules(id) ON DELETE CASCADE,
    slot_at     TEXT NOT NULL,
    created_at  TEXT NOT NULL
);

CREATE INDEX idx_schedule_runs_schedule ON schedule_runs (schedule_id, slot_at);

-- +goose Down
DROP TABLE schedule_runs;
DROP TABLE schedules;
