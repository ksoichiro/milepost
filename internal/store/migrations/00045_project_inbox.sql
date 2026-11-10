-- +goose Up
-- inbox: the project tasks go to when nobody has chosen a project yet. The
-- partial unique index keeps it to at most one project.
ALTER TABLE projects ADD COLUMN inbox INTEGER NOT NULL DEFAULT 0;
CREATE UNIQUE INDEX projects_one_inbox ON projects (inbox) WHERE inbox = 1;

-- +goose Down
DROP INDEX projects_one_inbox;
ALTER TABLE projects DROP COLUMN inbox;
