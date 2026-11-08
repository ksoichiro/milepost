-- +goose Up
-- projects.launch_template: the first prompt of Start agent for the project's
-- tasks, with {id}, {title} and {url} placeholders. Empty means the web UI's
-- built-in default.
ALTER TABLE projects ADD COLUMN launch_template TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN launch_template;
