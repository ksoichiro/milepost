-- +goose Up
-- A project chat is an agent session without a task, so task_id becomes
-- nullable. SQLite cannot drop NOT NULL in place, hence the rebuild. Dropping
-- agent_sessions with foreign keys on would cascade into agent_events (the
-- pragma cannot be switched inside goose's transaction), so the events are
-- copied aside, the child table is dropped first and both are recreated.
-- project_id is backfilled from the task; kind and title are new.
CREATE TABLE agent_events_keep AS SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events;
DROP TABLE agent_events;
CREATE TABLE agent_sessions_new (
    id                TEXT PRIMARY KEY,
    task_id           TEXT REFERENCES tasks(id) ON DELETE CASCADE,
    project_id        TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    kind              TEXT NOT NULL DEFAULT 'task',
    title             TEXT NOT NULL DEFAULT '',
    claude_session_id TEXT NOT NULL,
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
    resume_count      INTEGER NOT NULL DEFAULT 0
);
INSERT INTO agent_sessions_new (id, task_id, claude_session_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count, project_id, kind, title)
SELECT s.id, s.task_id, s.claude_session_id, s.worktree_path, s.branch, s.base_commit, s.model, s.effort, s.permission_mode, s.state, s.state_detail, s.host_pid, s.host_seen_at, s.actor, s.created_at, s.updated_at, s.finished_at, s.prompt, s.rate_limit, s.rate_limit_at, s.rate_limit_seq, s.start_trigger, s.attention, s.resume_at, s.resume_count, t.project_id, 'task', '' FROM agent_sessions s JOIN tasks t ON t.id = s.task_id;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX agent_sessions_task ON agent_sessions (task_id, created_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);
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
CREATE INDEX agent_sessions_project ON agent_sessions (project_id, kind, updated_at);

-- +goose Down
-- Chats have no task to go back to, so they are deleted (their events go with
-- them). The rest is the same rebuild in reverse.
DELETE FROM agent_sessions WHERE kind = 'chat';
CREATE TABLE agent_events_keep AS SELECT id, session_id, seq, source, type, payload, created_at FROM agent_events;
DROP TABLE agent_events;
CREATE TABLE agent_sessions_new (
    id                TEXT PRIMARY KEY,
    task_id           TEXT NOT NULL REFERENCES tasks(id) ON DELETE CASCADE,
    claude_session_id TEXT NOT NULL,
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
    resume_count      INTEGER NOT NULL DEFAULT 0
);
INSERT INTO agent_sessions_new (id, task_id, claude_session_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count)
SELECT id, task_id, claude_session_id, worktree_path, branch, base_commit, model, effort, permission_mode, state, state_detail, host_pid, host_seen_at, actor, created_at, updated_at, finished_at, prompt, rate_limit, rate_limit_at, rate_limit_seq, start_trigger, attention, resume_at, resume_count FROM agent_sessions;
DROP TABLE agent_sessions;
ALTER TABLE agent_sessions_new RENAME TO agent_sessions;
CREATE INDEX agent_sessions_task ON agent_sessions (task_id, created_at);
CREATE INDEX agent_sessions_state ON agent_sessions (state);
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
