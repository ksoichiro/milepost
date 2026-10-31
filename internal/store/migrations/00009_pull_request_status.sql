-- +goose Up
-- The last GitHub status of a pull request and when to stop polling it. All
-- NULL until the first check; status stays out of snapshot exports.
ALTER TABLE pull_requests ADD COLUMN state TEXT;
ALTER TABLE pull_requests ADD COLUMN is_draft INTEGER;
ALTER TABLE pull_requests ADD COLUMN checks TEXT;
ALTER TABLE pull_requests ADD COLUMN mergeable TEXT;
ALTER TABLE pull_requests ADD COLUMN checked_at TEXT;
ALTER TABLE pull_requests ADD COLUMN watch_until TEXT;
CREATE INDEX idx_pull_requests_watch_until ON pull_requests (watch_until);

-- +goose Down
DROP INDEX idx_pull_requests_watch_until;
ALTER TABLE pull_requests DROP COLUMN watch_until;
ALTER TABLE pull_requests DROP COLUMN checked_at;
ALTER TABLE pull_requests DROP COLUMN mergeable;
ALTER TABLE pull_requests DROP COLUMN checks;
ALTER TABLE pull_requests DROP COLUMN is_draft;
ALTER TABLE pull_requests DROP COLUMN state;
