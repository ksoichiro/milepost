-- +goose Up
ALTER TABLE refinements ADD COLUMN objection_kind TEXT;
ALTER TABLE refinements ADD COLUMN objection_reason TEXT;

-- +goose Down
ALTER TABLE refinements DROP COLUMN objection_reason;
ALTER TABLE refinements DROP COLUMN objection_kind;
