-- +goose Up
-- The directed kind "blocks": task_a_id is the prerequisite and task_b_id the
-- dependent task, so the ordering check only applies to undirected kinds.
CREATE TABLE relations_new (
    task_a_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    task_b_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_a_id, task_b_id, kind),
    CHECK (kind <> 'related' OR task_a_id < task_b_id)
);
INSERT INTO relations_new SELECT task_a_id, task_b_id, kind, created_at FROM relations;
DROP TABLE relations;
ALTER TABLE relations_new RENAME TO relations;

-- +goose Down
DELETE FROM relations WHERE kind <> 'related';
CREATE TABLE relations_old (
    task_a_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    task_b_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_a_id, task_b_id, kind),
    CHECK (task_a_id < task_b_id)
);
INSERT INTO relations_old SELECT task_a_id, task_b_id, kind, created_at FROM relations;
DROP TABLE relations;
ALTER TABLE relations_old RENAME TO relations;
