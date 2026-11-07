-- +goose Up
-- merge_method: how Merge and Merge and finish merge the project's pull
-- requests ("merge", "squash" or "rebase"). Empty follows the server-wide
-- setting, which is "merge" until Preferences changes it.
ALTER TABLE projects ADD COLUMN merge_method TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN merge_method;
