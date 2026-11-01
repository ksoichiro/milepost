-- +goose Up
-- refine_auto_start: backlog tasks of the project are refined once they have
-- not been edited for a while. Off by default because it spends Claude usage.
ALTER TABLE projects ADD COLUMN refine_auto_start INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE projects DROP COLUMN refine_auto_start;
