-- +goose Up
CREATE TABLE pull_requests (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    url        TEXT NOT NULL,
    number     INTEGER NOT NULL,
    branch     TEXT NOT NULL DEFAULT '',
    agent_id   TEXT NOT NULL DEFAULT '',
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (task_id, url)
);
CREATE INDEX pull_requests_url ON pull_requests (url);
CREATE INDEX pull_requests_number ON pull_requests (number);
CREATE INDEX pull_requests_branch ON pull_requests (branch);

-- +goose Down
DROP TABLE pull_requests;
