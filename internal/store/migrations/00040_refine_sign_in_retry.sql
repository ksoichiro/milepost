-- +goose Up
-- refinements.sign_in_retry_at: when automatic refine tries a run that failed
-- for want of a sign-in again (RFC 3339, NULL when no retry is pending). It is
-- set on the failed row that carries the failure comment.
-- refinements.sign_in_since: when the first such failure of the row was seen
-- (empty when none). It bounds the retries in time.
-- refinements.sign_in_origin: on a retry run, the ID of the failed row it
-- retries (empty otherwise). A retry that fails to sign in again is deleted
-- and the origin is scheduled once more, so the history does not grow.
ALTER TABLE refinements ADD COLUMN sign_in_retry_at TEXT;
ALTER TABLE refinements ADD COLUMN sign_in_since TEXT NOT NULL DEFAULT '';
ALTER TABLE refinements ADD COLUMN sign_in_origin TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE refinements DROP COLUMN sign_in_origin;
ALTER TABLE refinements DROP COLUMN sign_in_since;
ALTER TABLE refinements DROP COLUMN sign_in_retry_at;
