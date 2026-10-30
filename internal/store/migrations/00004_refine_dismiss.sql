-- +goose Up
ALTER TABLE refinements ADD COLUMN dismissed_at TEXT;

-- +goose Down
ALTER TABLE refinements DROP COLUMN dismissed_at;
