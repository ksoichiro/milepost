-- +goose Up
-- agent_local_files: glob patterns, relative to the repository root, of
-- untracked files copied into an agent session's worktree. A JSON array.
ALTER TABLE projects ADD COLUMN agent_local_files TEXT NOT NULL DEFAULT '["CLAUDE.local.md",".claude/settings.local.json"]';

-- +goose Down
ALTER TABLE projects DROP COLUMN agent_local_files;
