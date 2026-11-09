-- +goose Up
-- projects.refine_review_to_todo: marking an auto-applied refinement reviewed
-- also moves a backlog task to the project's first todo status. Existing
-- projects get it on, like refine_auto_apply.
ALTER TABLE projects ADD COLUMN refine_review_to_todo INTEGER NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE projects DROP COLUMN refine_review_to_todo;
