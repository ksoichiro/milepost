-- +goose Up
-- host_token: the token of the host that last fetched the session's start
-- parameters. A host that sends another token has been replaced and is
-- refused, so a host that came back from sleep cannot run beside its
-- successor. Empty until the first host starts.
ALTER TABLE agent_sessions ADD COLUMN host_token TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN host_token;
