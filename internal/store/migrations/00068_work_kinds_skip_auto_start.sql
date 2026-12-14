-- +goose Up
-- A kind can keep its tasks out of auto start (for example a decision, which
-- waits for the owner's answer). Manual and bulk starts are not affected.
ALTER TABLE work_kinds ADD COLUMN skip_auto_start INTEGER NOT NULL DEFAULT 0;
-- A decision kind added before this column existed gets the same setting as
-- the preset.
UPDATE work_kinds SET skip_auto_start = 1 WHERE lower(name) = 'decision';

-- +goose Down
ALTER TABLE work_kinds DROP COLUMN skip_auto_start;
