-- +goose Up
-- projects.merged_review_enabled: turns the Merged view and its unreviewed
-- count badge on or off per project. Existing projects keep them on.
ALTER TABLE projects ADD COLUMN merged_review_enabled INTEGER NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE projects DROP COLUMN merged_review_enabled;
