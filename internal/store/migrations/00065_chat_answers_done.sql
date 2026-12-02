-- +goose Up
-- A chat that stopped (idle_timeout) now stays in the owner's attention list
-- until it is marked done, so its answer is not forgotten. Mark the chats that
-- are already stopped done, so that every old chat does not show up at once.
-- Sending a message to one reopens it.
UPDATE agent_sessions SET done_at = updated_at
WHERE kind = 'chat' AND state = 'stopped' AND done_at = '';

-- +goose Down
-- The marks cannot be told from the owner's own.
SELECT 1;
