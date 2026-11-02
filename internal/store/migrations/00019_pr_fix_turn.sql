-- +goose Up
-- When fuda asked an agent to fix CI, the time and the head commit of the
-- request and how often a reading after the agent's turn still found that head
-- failing, so a turn that ends without a push can be told from one still running.
ALTER TABLE pull_requests ADD COLUMN fix_requested_at TEXT;
ALTER TABLE pull_requests ADD COLUMN fix_head TEXT NOT NULL DEFAULT '';
ALTER TABLE pull_requests ADD COLUMN stale_fix_reads INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE pull_requests DROP COLUMN stale_fix_reads;
ALTER TABLE pull_requests DROP COLUMN fix_head;
ALTER TABLE pull_requests DROP COLUMN fix_requested_at;
