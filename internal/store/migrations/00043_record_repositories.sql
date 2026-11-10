-- +goose Up
-- repo_managed: fuda created or cloned repo_path under its repos directory.
-- repo_clone_url: the remote it was cloned from, so a missing checkout can be
-- cloned again; empty for a repository fuda initialized.
ALTER TABLE projects ADD COLUMN repo_managed INTEGER NOT NULL DEFAULT 0;
ALTER TABLE projects ADD COLUMN repo_clone_url TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE projects DROP COLUMN repo_clone_url;
ALTER TABLE projects DROP COLUMN repo_managed;
