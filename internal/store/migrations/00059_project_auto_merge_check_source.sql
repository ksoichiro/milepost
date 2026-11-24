-- +goose Up
-- auto_merge_check_source: where gate 7 of the auto-merge gets its evidence.
-- "command" is fuda running auto_merge_check_command, "github_ci" is the pull
-- request's own CI result (only for integration "pr", which the store checks).
ALTER TABLE projects ADD COLUMN auto_merge_check_source TEXT NOT NULL DEFAULT 'command';

-- +goose Down
ALTER TABLE projects DROP COLUMN auto_merge_check_source;
