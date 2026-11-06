-- +goose Up
-- refinements.backend: the CLI that ran the refinement, "claude" or "codex".
-- Rows from before the column existed ran with claude unless the server was
-- configured for codex, which was only possible for a short time.
ALTER TABLE refinements ADD COLUMN backend TEXT NOT NULL DEFAULT 'claude';
-- projects.refine_auto_backend: the CLI automatic refine uses for the project.
-- Empty follows the server default backend.
ALTER TABLE projects ADD COLUMN refine_auto_backend TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN refine_auto_backend;
ALTER TABLE refinements DROP COLUMN backend;
