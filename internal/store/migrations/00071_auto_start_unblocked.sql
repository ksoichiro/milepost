-- +goose Up
-- agent_auto_start_unblocked: whether a todo task of the project may start
-- outside the auto start windows right after its prerequisite is finished.
ALTER TABLE projects ADD COLUMN agent_auto_start_unblocked INTEGER NOT NULL DEFAULT 0;
-- One row per task whose prerequisite was just finished and that the scheduler
-- may therefore start outside the windows. Kept in the database so that a
-- release waiting for a free slot survives a restart.
CREATE TABLE auto_start_releases (
    task_id TEXT PRIMARY KEY REFERENCES tasks(id) ON DELETE CASCADE,
    blocker_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    created_at TEXT NOT NULL
);
CREATE INDEX idx_auto_start_releases_blocker ON auto_start_releases(blocker_id);

-- +goose Down
DROP TABLE auto_start_releases;
ALTER TABLE projects DROP COLUMN agent_auto_start_unblocked;
