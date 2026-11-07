-- +goose Up
ALTER TABLE refinements ADD COLUMN proposed_label TEXT;

-- +goose Down
ALTER TABLE refinements DROP COLUMN proposed_label;
