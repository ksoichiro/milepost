-- +goose Up
-- A help chat (a question about fuda itself) belongs to no project, so
-- project_id becomes nullable. SQLite cannot drop NOT NULL in place, hence the
-- rebuild, done as in 00021: agent_events is the only table that references
-- agent_sessions, and dropping the parent with foreign keys on would cascade
-- into it, so its rows are copied aside and the child is dropped first.
CREATE TABLE agent_events_keep AS SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events;
DROP TABLE agent_events;
CREATE TABLE agent_sessions_new (
    id                TEXT PRIMARY KEY,
    task_id           TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    project_id        TEXT REFERENCES projects(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL DEFAULT 'task',
    title             TEXT NOT NULL DEFAULT '',
    conversation_id   TEXT NOT NULL,
    worktree_path     TEXT NOT NULL DEFAULT '',
    branch            TEXT NOT NULL DEFAULT '',
    base_commit       TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    effort            TEXT NOT NULL DEFAULT '',
    permission_mode   TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL,
    state_detail      TEXT NOT NULL DEFAULT '',
    host_pid          INTEGER NOT NULL DEFAULT 0,
    host_seen_at      TEXT,
    actor             TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    finished_at       TEXT,
    prompt            TEXT NOT NULL DEFAULT '',
    rate_limit        TEXT NOT NULL DEFAULT '',
    rate_limit_at     TEXT NOT NULL DEFAULT '',
    rate_limit_seq    INTEGER NOT NULL DEFAULT 0,
    start_trigger     TEXT NOT NULL DEFAULT 'manual',
    attention         TEXT NOT NULL DEFAULT '',
    resume_at         TEXT NOT NULL DEFAULT '',
    resume_count      INTEGER NOT NULL DEFAULT 0,
    subject_task_id   TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    done_at           TEXT NOT NULL DEFAULT '',
    backend           TEXT NOT NULL DEFAULT 'claude',
    host_token        TEXT NOT NULL DEFAULT '',
    resume_kind       TEXT NOT NULL DEFAULT '',
    sign_in_since     TEXT NOT NULL DEFAULT '',
    prompt_images     TEXT NOT NULL DEFAULT ''
);
INSERT INTO agent_sessions_new (id, task_id, project_id, kind, title, conversation_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count, subject_task_id, done_at, backend, host_token, resume_kind, sign_in_since, prompt_images)
SELECT id, task_id, project_id, kind, title, conversation_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count, subject_task_id, done_at, backend, host_token, resume_kind, sign_in_since, prompt_images FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX agent_sessions_task ON agent_sessions (task_id, created_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);
CREATE INDEX agent_sessions_project ON agent_sessions (project_id, kind, updated_at);
CREATE INDEX agent_sessions_subject ON agent_sessions (subject_task_id);
CREATE TABLE agent_events (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    source     TEXT NOT NULL,
    type       TEXT NOT NULL,
    payload    TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (session_id, seq)
);
INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events_keep;
DROP TABLE agent_events_keep;

-- +goose Down
-- Help chats have no project to go back to, so they are deleted (their events
-- go with them). The rest is the same rebuild in reverse.
DELETE FROM agent_sessions WHERE project_id IS NULL;
CREATE TABLE agent_events_keep AS SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events;
DROP TABLE agent_events;
CREATE TABLE agent_sessions_new (
    id                TEXT PRIMARY KEY,
    task_id           TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    project_id        TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL DEFAULT 'task',
    title             TEXT NOT NULL DEFAULT '',
    conversation_id   TEXT NOT NULL,
    worktree_path     TEXT NOT NULL DEFAULT '',
    branch            TEXT NOT NULL DEFAULT '',
    base_commit       TEXT NOT NULL DEFAULT '',
    model             TEXT NOT NULL DEFAULT '',
    effort            TEXT NOT NULL DEFAULT '',
    permission_mode   TEXT NOT NULL DEFAULT '',
    state             TEXT NOT NULL,
    state_detail      TEXT NOT NULL DEFAULT '',
    host_pid          INTEGER NOT NULL DEFAULT 0,
    host_seen_at      TEXT,
    actor             TEXT NOT NULL,
    created_at        TEXT NOT NULL,
    updated_at        TEXT NOT NULL,
    finished_at       TEXT,
    prompt            TEXT NOT NULL DEFAULT '',
    rate_limit        TEXT NOT NULL DEFAULT '',
    rate_limit_at     TEXT NOT NULL DEFAULT '',
    rate_limit_seq    INTEGER NOT NULL DEFAULT 0,
    start_trigger     TEXT NOT NULL DEFAULT 'manual',
    attention         TEXT NOT NULL DEFAULT '',
    resume_at         TEXT NOT NULL DEFAULT '',
    resume_count      INTEGER NOT NULL DEFAULT 0,
    subject_task_id   TEXT REFERENCES tasks(id) ON DELETE SET NULL,
    done_at           TEXT NOT NULL DEFAULT '',
    backend           TEXT NOT NULL DEFAULT 'claude',
    host_token        TEXT NOT NULL DEFAULT '',
    resume_kind       TEXT NOT NULL DEFAULT '',
    sign_in_since     TEXT NOT NULL DEFAULT '',
    prompt_images     TEXT NOT NULL DEFAULT ''
);
INSERT INTO agent_sessions_new (id, task_id, project_id, kind, title, conversation_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count, subject_task_id, done_at, backend, host_token, resume_kind, sign_in_since, prompt_images)
SELECT id, task_id, project_id, kind, title, conversation_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count, subject_task_id, done_at, backend, host_token, resume_kind, sign_in_since, prompt_images FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX agent_sessions_task ON agent_sessions (task_id, created_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);
CREATE INDEX agent_sessions_project ON agent_sessions (project_id, kind, updated_at);
CREATE INDEX agent_sessions_subject ON agent_sessions (subject_task_id);
CREATE TABLE agent_events (
    id         TEXT PRIMARY KEY,
    session_id TEXT NOT NULL REFERENCES agent_sessions(id) ON DELETE CASCADE,
    seq        INTEGER NOT NULL,
    source     TEXT NOT NULL,
    type       TEXT NOT NULL,
    payload    TEXT NOT NULL,
    created_at TEXT NOT NULL,
    UNIQUE (session_id, seq)
);
INSERT INTO agent_events (id, session_id, seq, source, type, payload, created_at) SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events_keep;
DROP TABLE agent_events_keep;
