-- +goose Up
-- projects.refine_instructions: text the owner appends to the refine prompt for
-- the project's tasks. Empty means none.
ALTER TABLE projects ADD COLUMN refine_instructions TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN refine_instructions;
