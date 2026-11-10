-- +goose Up
-- inbox_sorts: one AI run that rewrites an inbox task and picks its project
-- (inbox design 5.2). The newest row of a task drives its row and detail.
CREATE TABLE inbox_sorts (
    id            TEXT PRIMARY KEY,
    task_id       TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    state         TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    actor         TEXT NOT NULL,
    backend       TEXT NOT NULL DEFAULT '',
    base_title    TEXT NOT NULL,
    base_body     TEXT,
    -- read_state: none (no link), unavailable (no read tools), read, unread
    -- (the read step could not open the link), failed (the read step failed).
    read_state    TEXT NOT NULL DEFAULT '',
    read_text     TEXT NOT NULL DEFAULT '',
    decision      TEXT NOT NULL DEFAULT '' CHECK (decision IN ('', 'move', 'stay')),
    project       TEXT NOT NULL DEFAULT '',
    candidates    TEXT NOT NULL DEFAULT '[]',
    reason        TEXT NOT NULL DEFAULT '',
    proposed_title TEXT NOT NULL DEFAULT '',
    proposed_body  TEXT NOT NULL DEFAULT '',
    -- outcome: moved, stayed, refused (the move rules refused it), discarded
    -- (the task left the inbox or closed while the run went).
    outcome       TEXT NOT NULL DEFAULT '',
    moved_to      TEXT NOT NULL DEFAULT '',
    rewritten     INTEGER NOT NULL DEFAULT 0,
    comment_id    TEXT,
    error_kind    TEXT NOT NULL DEFAULT '',
    error_detail  TEXT NOT NULL DEFAULT '',
    created_at    TEXT NOT NULL,
    finished_at   TEXT
);
CREATE INDEX inbox_sorts_task ON inbox_sorts(task_id, created_at);
-- One running sort per task.
CREATE UNIQUE INDEX inbox_sorts_one_running ON inbox_sorts(task_id) WHERE state = 'running';

-- inbox_auto_move: whether a sort that picked a project moves the task there
-- (on) or only offers it as a choice (off).
ALTER TABLE projects ADD COLUMN inbox_auto_move INTEGER NOT NULL DEFAULT 1;

-- +goose Down
ALTER TABLE projects DROP COLUMN inbox_auto_move;
DROP TABLE inbox_sorts;
