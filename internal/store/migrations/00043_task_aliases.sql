-- +goose Up
-- task_aliases: the project and number a task had before it was moved to
-- another project, so its old display ID keeps resolving. Numbers are never
-- reused (next_task_number only grows), so an alias never collides with a
-- live task of the same project.
CREATE TABLE task_aliases (
    project_id TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    number     INTEGER NOT NULL,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL,
    PRIMARY KEY (project_id, number)
);
CREATE INDEX task_aliases_task ON task_aliases (task_id);

-- +goose Down
DROP INDEX task_aliases_task;
DROP TABLE task_aliases;
