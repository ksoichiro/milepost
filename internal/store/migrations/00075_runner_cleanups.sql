-- +goose Up
-- A worktree on a Remote Runner that nobody needs any more, while the runner
-- could not be asked to remove it. There is no reference to the task or the
-- session, so the row outlives both. step says how the worktree may be removed
-- and target what its branch was merged into. closed_at is set when the
-- worktree is gone, or when it stays and note says why.
CREATE TABLE runner_cleanups (
    id            TEXT PRIMARY KEY,
    runner_id     TEXT NOT NULL REFERENCES runners(id) ON DELETE CASCADE,
    project_id    TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    session_id    TEXT NOT NULL,
    repo_path     TEXT NOT NULL,
    worktree_path TEXT NOT NULL,
    branch        TEXT NOT NULL,
    step          TEXT NOT NULL,
    target        TEXT NOT NULL DEFAULT '',
    reason        TEXT NOT NULL,
    created_at    TEXT NOT NULL,
    closed_at     TEXT,
    note          TEXT NOT NULL DEFAULT ''
);
CREATE INDEX idx_runner_cleanups_open ON runner_cleanups(runner_id) WHERE closed_at IS NULL;

-- Where the repository of a session on a Remote Runner is on that machine. It
-- is kept with the session because the runner can leave the project's list
-- while the worktree is still there.
ALTER TABLE agent_sessions ADD COLUMN runner_repo_path TEXT NOT NULL DEFAULT '';

-- What the server needs to go on with a job after a restart. A job without it
-- fails when the server stops.
ALTER TABLE agent_jobs ADD COLUMN plan TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_jobs DROP COLUMN plan;
ALTER TABLE agent_sessions DROP COLUMN runner_repo_path;
DROP TABLE runner_cleanups;
