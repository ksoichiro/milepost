-- +goose Up
-- Branches recorded on a task without a pull request. merge_commit is filled
-- in once the merge reached origin/main, which is final, so later reads can
-- skip the git check. head_sha may be empty (unknown).
CREATE TABLE task_branches (
    id           TEXT PRIMARY KEY,
    task_id      TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    branch       TEXT NOT NULL,
    head_sha     TEXT NOT NULL DEFAULT '',
    agent_id     TEXT NOT NULL DEFAULT '',
    actor        TEXT NOT NULL,
    merge_commit TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    UNIQUE (task_id, branch)
);
CREATE INDEX task_branches_branch ON task_branches (branch);

-- integration: how finished work reaches main, "pr" or "local-merge".
ALTER TABLE projects ADD COLUMN integration TEXT NOT NULL DEFAULT 'pr';

-- +goose Down
ALTER TABLE projects DROP COLUMN integration;
DROP TABLE task_branches;
