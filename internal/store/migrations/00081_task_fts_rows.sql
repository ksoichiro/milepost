-- +goose Up
-- tasks_fts cannot look a row up by task_id, which is not indexed, so finding
-- the row of a task read the whole index. This keeps the rowid of each one.
-- No foreign key: a row belongs to its tasks_fts row, and the code that deletes
-- that one deletes both.
CREATE TABLE task_fts_rows (
    fts_rowid INTEGER PRIMARY KEY,
    task_id   TEXT NOT NULL UNIQUE
);
INSERT INTO task_fts_rows (fts_rowid, task_id) SELECT rowid, task_id FROM tasks_fts;

-- +goose Down
DROP TABLE task_fts_rows;
