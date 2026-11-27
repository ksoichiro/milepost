-- +goose Up
-- auto_merges: the merge commits that the gated auto-merge made, written when
-- the merge is done. The Merged view marks these rows without parsing the
-- record comment, which says "unknown" when the commit could not be read. Like
-- merge_reviews it is keyed by the merge commit, not by a task.
CREATE TABLE auto_merges (
    project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    merge_commit TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    PRIMARY KEY (project_id, merge_commit)
);

-- +goose Down
DROP TABLE auto_merges;
