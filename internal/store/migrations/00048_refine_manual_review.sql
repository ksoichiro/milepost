-- +goose Up
-- A manual Apply can now be reviewed like an auto-applied one. Mark the ones
-- applied before this change as reviewed, so old tasks do not all show up as
-- waiting for review at once.
UPDATE refinements SET reviewed_at = applied_at
WHERE applied_at IS NOT NULL AND auto_applied = 0 AND reviewed_at IS NULL;

-- +goose Down
-- The backfill cannot be told apart from real reviews, so nothing to undo.
SELECT 1;
