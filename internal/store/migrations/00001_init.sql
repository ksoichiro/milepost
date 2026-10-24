-- +goose Up
CREATE TABLE projects (
    id               TEXT PRIMARY KEY,
    prefix           TEXT NOT NULL UNIQUE,
    name             TEXT NOT NULL,
    description      TEXT NOT NULL DEFAULT '',
    next_task_number INTEGER NOT NULL DEFAULT 1,
    archived_at      TEXT,
    created_at       TEXT NOT NULL,
    updated_at       TEXT NOT NULL
);

CREATE TABLE task_types (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id),
    name       TEXT NOT NULL,
    rank       TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (project_id, name)
);

CREATE TABLE statuses (
    id         TEXT PRIMARY KEY,
    project_id TEXT NOT NULL REFERENCES projects(id),
    name       TEXT NOT NULL,
    category   TEXT NOT NULL,
    rank       TEXT NOT NULL,
    is_default INTEGER NOT NULL DEFAULT 0,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL,
    UNIQUE (project_id, name)
);

CREATE TABLE milestones (
    id           TEXT PRIMARY KEY,
    project_id   TEXT NOT NULL REFERENCES projects(id),
    name         TEXT NOT NULL,
    description  TEXT NOT NULL DEFAULT '',
    rank         TEXT NOT NULL,
    target_date  TEXT,
    completed_at TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    UNIQUE (project_id, name)
);

CREATE TABLE tasks (
    id           TEXT PRIMARY KEY,
    project_id   TEXT NOT NULL REFERENCES projects(id),
    number       INTEGER NOT NULL,
    title        TEXT NOT NULL,
    body         TEXT NOT NULL DEFAULT '',
    type_id      TEXT NOT NULL REFERENCES task_types(id),
    status_id    TEXT NOT NULL REFERENCES statuses(id),
    priority     TEXT NOT NULL DEFAULT '',
    rank         TEXT NOT NULL,
    parent_id    TEXT REFERENCES tasks(id),
    milestone_id TEXT REFERENCES milestones(id),
    completed_at TEXT,
    created_at   TEXT NOT NULL,
    updated_at   TEXT NOT NULL,
    UNIQUE (project_id, number)
);

CREATE INDEX idx_tasks_project_rank ON tasks (project_id, rank);
CREATE INDEX idx_tasks_parent ON tasks (parent_id);
CREATE INDEX idx_tasks_milestone ON tasks (milestone_id);
CREATE INDEX idx_tasks_status ON tasks (status_id);

CREATE TABLE comments (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    body       TEXT NOT NULL,
    actor      TEXT NOT NULL,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX idx_comments_task ON comments (task_id);

CREATE TABLE relations (
    task_a_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    task_b_id  TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    kind       TEXT NOT NULL,
    created_at TEXT NOT NULL,
    PRIMARY KEY (task_a_id, task_b_id, kind),
    CHECK (task_a_id < task_b_id)
);

CREATE TABLE activity (
    id         TEXT PRIMARY KEY,
    task_id    TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    actor      TEXT NOT NULL,
    at         TEXT NOT NULL,
    field      TEXT NOT NULL,
    old_value  TEXT,
    new_value  TEXT,
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

CREATE INDEX idx_activity_task ON activity (task_id);

CREATE TABLE events (
    id         TEXT PRIMARY KEY,
    at         TEXT NOT NULL,
    type       TEXT NOT NULL,
    project_id TEXT,
    task_id    TEXT,
    actor      TEXT NOT NULL DEFAULT '',
    payload    TEXT NOT NULL DEFAULT '{}',
    created_at TEXT NOT NULL,
    updated_at TEXT NOT NULL
);

-- Filled by application code, not triggers.
CREATE VIRTUAL TABLE tasks_fts USING fts5(
    task_id UNINDEXED,
    title,
    body,
    comments,
    tokenize = 'unicode61'
);

-- +goose Down
DROP TABLE tasks_fts;
DROP TABLE events;
DROP TABLE activity;
DROP TABLE relations;
DROP TABLE comments;
DROP TABLE tasks;
DROP TABLE milestones;
DROP TABLE statuses;
DROP TABLE task_types;
DROP TABLE projects;
