-- +goose Up
-- How many task sessions may work on a runner at once, 0 for no limit, and the
-- CPU and memory of its last heartbeat as JSON, empty when it sent none.
ALTER TABLE runners ADD COLUMN max_sessions INTEGER NOT NULL DEFAULT 0;
ALTER TABLE runners ADD COLUMN load TEXT NOT NULL DEFAULT '';
-- The runner a start is expected on. runner_id stays empty until a runner has
-- made the worktree, and until then the start has to count somewhere.
ALTER TABLE agent_sessions ADD COLUMN planned_runner_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN planned_runner_id;
ALTER TABLE runners DROP COLUMN load;
ALTER TABLE runners DROP COLUMN max_sessions;
