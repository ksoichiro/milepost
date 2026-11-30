-- +goose Up
-- owner_merges: the merge commits that the owner made with Merge or Merge and
-- finish, written when the merge is done. The owner looked at the change before
-- merging it, so the Merged view and its badge leave these rows out of what
-- needs a review. Like auto_merges it is keyed by the merge commit, not by a
-- task.
CREATE TABLE owner_merges (
    project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    merge_commit TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    PRIMARY KEY (project_id, merge_commit)
);

-- +goose Down
DROP TABLE owner_merges;
