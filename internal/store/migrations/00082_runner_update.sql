-- +goose Up
-- What the runner last said about following the server's version, as JSON and
-- empty when it said nothing, and how often the owner pressed "Retry".
ALTER TABLE runners ADD COLUMN update_report TEXT NOT NULL DEFAULT '';
ALTER TABLE runners ADD COLUMN update_retry INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE runners DROP COLUMN update_retry;
ALTER TABLE runners DROP COLUMN update_report;
