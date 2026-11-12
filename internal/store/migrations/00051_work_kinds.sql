-- +goose Up
-- Kinds of work (for example answering review comments) with instructions for
-- refine and agents. They are defined once for the server, and a project lists
-- the names it uses in projects.work_kinds.
CREATE TABLE work_kinds (
    id                  TEXT PRIMARY KEY,
    name                TEXT NOT NULL,
    color               TEXT NOT NULL DEFAULT '',
    description         TEXT NOT NULL DEFAULT '',
    refine_instructions TEXT NOT NULL DEFAULT '',
    agent_instructions  TEXT NOT NULL DEFAULT '',
    created_at          TEXT NOT NULL,
    updated_at          TEXT NOT NULL
);
CREATE UNIQUE INDEX work_kinds_name ON work_kinds (lower(name));
ALTER TABLE projects ADD COLUMN work_kinds TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE projects DROP COLUMN work_kinds;
DROP TABLE work_kinds;
