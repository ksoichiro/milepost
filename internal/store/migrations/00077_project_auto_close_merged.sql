-- +goose Up
-- projects.auto_close_merged: moves a finished task to Done on its own when
-- nothing is left for the owner.
ALTER TABLE projects ADD COLUMN auto_close_merged INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE projects DROP COLUMN auto_close_merged;
