-- +goose Up
-- instruction_paths: glob patterns, relative to the repository root, of files
-- that change what an agent is told or allowed to do. A branch or pull request
-- touching one needs the owner's confirmation before Merge. An empty list uses
-- the built-in default.
ALTER TABLE projects ADD COLUMN instruction_paths TEXT NOT NULL DEFAULT '[]';

-- +goose Down
ALTER TABLE projects DROP COLUMN instruction_paths;
