-- +goose Up
-- summary: one line shown on the task map. While a task waits it says who was
-- asked what, and once it is done it says what was decided and why.
ALTER TABLE tasks ADD COLUMN summary TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE tasks DROP COLUMN summary;
