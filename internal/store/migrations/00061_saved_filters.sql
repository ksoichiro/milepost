-- +goose Up
-- Named task-list filter queries the owner saves once and recalls from any
-- device. They are shared by every project, so there is no project_id.
CREATE TABLE saved_filters (
    id         TEXT PRIMARY KEY,
    name       TEXT NOT NULL,
    query      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);
CREATE UNIQUE INDEX saved_filters_name ON saved_filters (lower(name));

-- +goose Down
DROP TABLE saved_filters;
