-- +goose Up
-- The ID of the runner the owner chose for the start of a session, empty when
-- the choice was left to the project's list. runner_id is where the session
-- ended up, which does not say whether anybody asked for it. An automatic
-- restart of a failed start needs to know.
ALTER TABLE agent_sessions ADD COLUMN chosen_runner_id TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN chosen_runner_id;
