-- +goose Up
-- A task chat is a project chat about one task. The task is only its subject:
-- task_id stays NULL so every task view keeps ignoring chats. Deleting the
-- task keeps the conversation.
ALTER TABLE agent_sessions ADD COLUMN subject_task_id TEXT REFERENCES tasks(id) ON DELETE SET NULL;
CREATE INDEX agent_sessions_subject ON agent_sessions (subject_task_id);

-- +goose Down
DROP INDEX agent_sessions_subject;
ALTER TABLE agent_sessions DROP COLUMN subject_task_id;
