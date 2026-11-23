-- +goose Up
-- auto_merge: which finished work the gated auto-merge may take into main
-- ("off" or "docs_tests"). auto_merge_check_command: the command fuda runs to
-- check a branch before it is merged. An empty command lets only
-- documentation-only changes pass the check gate.
ALTER TABLE projects ADD COLUMN auto_merge TEXT NOT NULL DEFAULT 'off';
ALTER TABLE projects ADD COLUMN auto_merge_check_command TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN auto_merge_check_command;
ALTER TABLE projects DROP COLUMN auto_merge;
