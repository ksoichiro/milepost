-- +goose Up
-- State fuda keeps to react to CI results and conflicts of agent pull
-- requests: the head commit last read, what was already asked of GitHub or the
-- agent, and a hold that keeps the pull request watched after watch_until.
ALTER TABLE pull_requests ADD COLUMN head_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE pull_requests ADD COLUMN rerun_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE pull_requests ADD COLUMN fix_requests INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pull_requests ADD COLUMN resolve_requests INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pull_requests ADD COLUMN resolve_requested_at TEXT;
ALTER TABLE pull_requests ADD COLUMN resolve_head TEXT NOT NULL DEFAULT '';
ALTER TABLE pull_requests ADD COLUMN stale_conflict_reads INTEGER NOT NULL DEFAULT 0;
ALTER TABLE pull_requests ADD COLUMN hold_until TEXT;
ALTER TABLE agent_sessions ADD COLUMN attention TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN attention;
ALTER TABLE pull_requests DROP COLUMN hold_until;
ALTER TABLE pull_requests DROP COLUMN stale_conflict_reads;
ALTER TABLE pull_requests DROP COLUMN resolve_head;
ALTER TABLE pull_requests DROP COLUMN resolve_requested_at;
ALTER TABLE pull_requests DROP COLUMN resolve_requests;
ALTER TABLE pull_requests DROP COLUMN fix_requests;
ALTER TABLE pull_requests DROP COLUMN rerun_sha;
ALTER TABLE pull_requests DROP COLUMN head_sha;
