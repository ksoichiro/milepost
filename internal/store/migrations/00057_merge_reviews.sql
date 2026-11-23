-- +goose Up
-- merge_reviews: the owner's mark on a merge commit of a project's main
-- branch, from the Merged view. It is keyed by the merge commit, not by a task,
-- because a merge with no task has to be markable too. A mark never changes a
-- task.
CREATE TABLE merge_reviews (
    project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    merge_commit TEXT NOT NULL,
    verdict      TEXT NOT NULL CHECK (verdict IN ('ok', 'problem')),
    note         TEXT NOT NULL DEFAULT '',
    actor        TEXT NOT NULL,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    PRIMARY KEY (project_id, merge_commit)
);

-- +goose Down
DROP TABLE merge_reviews;
