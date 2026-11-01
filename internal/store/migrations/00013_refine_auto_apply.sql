-- +goose Up
-- refine_auto_apply: a finished refinement is applied without waiting for the
-- owner. Existing projects get it on, like new ones.
ALTER TABLE projects ADD COLUMN refine_auto_apply INTEGER NOT NULL DEFAULT 1;
-- auto_applied marks an apply made by the server, reviewed_at the moment the
-- owner acknowledged it.
ALTER TABLE refinements ADD COLUMN auto_applied INTEGER NOT NULL DEFAULT 0;
ALTER TABLE refinements ADD COLUMN reviewed_at TEXT;

-- +goose Down
ALTER TABLE refinements DROP COLUMN reviewed_at;
ALTER TABLE refinements DROP COLUMN auto_applied;
ALTER TABLE projects DROP COLUMN refine_auto_apply;
