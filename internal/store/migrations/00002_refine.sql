-- +goose Up
ALTER TABLE projects ADD COLUMN repo_path TEXT;
ALTER TABLE projects ADD COLUMN refine_language TEXT;

CREATE TABLE refinements (
    id                 TEXT PRIMARY KEY,
    task_id            TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    state              TEXT NOT NULL,
    actor              TEXT NOT NULL,
    base_title         TEXT NOT NULL,
    base_body          TEXT,
    proposed_title     TEXT,
    proposed_body      TEXT,
    error_kind         TEXT,
    error_detail       TEXT,
    comment_id         TEXT REFERENCES comments(id) ON DELETE SET NULL,
    started_at         TEXT NOT NULL,
    process_started_at TEXT,
    finished_at        TEXT,
    applied_at         TEXT,
    created_at         TEXT NOT NULL,
    updated_at         TEXT NOT NULL
);

CREATE INDEX idx_refinements_task ON refinements (task_id);

-- At most one running refinement per task.
CREATE UNIQUE INDEX refinements_one_running ON refinements (task_id) WHERE state = 'running';

-- +goose Down
DROP TABLE refinements;
ALTER TABLE projects DROP COLUMN refine_language;
ALTER TABLE projects DROP COLUMN repo_path;
