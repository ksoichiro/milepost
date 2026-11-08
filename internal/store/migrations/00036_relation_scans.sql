-- +goose Up
-- relation_scans: one on-demand AI comparison of a task against the other tasks
-- of its project. relation_candidates: the duplicate or related tasks it found.
-- A candidate becomes a relation only when the owner links it.
CREATE TABLE relation_scans (
    id          TEXT PRIMARY KEY,
    task_id     TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    state       TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    actor       TEXT NOT NULL,
    backend     TEXT NOT NULL DEFAULT '',
    compared    INTEGER NOT NULL DEFAULT 0,
    error       TEXT NOT NULL DEFAULT '',
    created_at  TEXT NOT NULL,
    finished_at TEXT
);
CREATE INDEX relation_scans_task ON relation_scans(task_id, created_at);
-- One running scan per task.
CREATE UNIQUE INDEX relation_scans_one_running ON relation_scans(task_id) WHERE state = 'running';

CREATE TABLE relation_candidates (
    id            TEXT PRIMARY KEY,
    scan_id       TEXT NOT NULL REFERENCES relation_scans(id) ON DELETE CASCADE,
    other_task_id TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind          TEXT NOT NULL CHECK (kind IN ('related', 'duplicates', 'duplicated_by')),
    reason        TEXT NOT NULL DEFAULT '',
    status        TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'linked', 'dismissed')),
    decided_at    TEXT,
    created_at    TEXT NOT NULL
);
CREATE INDEX relation_candidates_scan ON relation_candidates(scan_id);

-- +goose Down
DROP TABLE relation_candidates;
DROP TABLE relation_scans;
