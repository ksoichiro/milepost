-- +goose Up
-- ai_searches: one run of the Tasks view AI search, kept as a record so that
-- frequent conditions can later become deterministic filters.
-- ai_search_matches: the tasks the AI picked when the filter it wrote could
-- not say the whole condition.
CREATE TABLE ai_searches (
    id              TEXT PRIMARY KEY,
    project_id      TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    actor           TEXT NOT NULL,
    backend         TEXT NOT NULL DEFAULT '',
    text            TEXT NOT NULL,
    query           TEXT NOT NULL DEFAULT '',
    judged          INTEGER NOT NULL DEFAULT 0,
    remainder       TEXT NOT NULL DEFAULT '',
    compared        INTEGER NOT NULL DEFAULT 0,
    state           TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    error           TEXT NOT NULL DEFAULT '',
    saved_filter_id TEXT REFERENCES saved_filters(id) ON DELETE SET NULL,
    saved           INTEGER NOT NULL DEFAULT 0,
    created_at      TEXT NOT NULL,
    finished_at     TEXT
);
CREATE INDEX ai_searches_project ON ai_searches(project_id, created_at);
CREATE INDEX ai_searches_created ON ai_searches(created_at);

CREATE TABLE ai_search_matches (
    search_id TEXT NOT NULL REFERENCES ai_searches(id) ON DELETE CASCADE,
    position  INTEGER NOT NULL,
    task_id   TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    reason    TEXT NOT NULL DEFAULT '',
    PRIMARY KEY (search_id, position)
);

-- A saved AI search keeps its condition; judge marks one that needs the AI to
-- read the tasks each time it is applied.
ALTER TABLE saved_filters ADD COLUMN text TEXT NOT NULL DEFAULT '';
ALTER TABLE saved_filters ADD COLUMN judge INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE saved_filters DROP COLUMN judge;
ALTER TABLE saved_filters DROP COLUMN text;
DROP TABLE ai_search_matches;
DROP TABLE ai_searches;
