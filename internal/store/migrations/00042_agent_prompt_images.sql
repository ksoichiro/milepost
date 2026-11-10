-- +goose Up
-- agent_sessions.prompt_images: ids of the images attached to the first prompt,
-- comma separated. The host reads them with the prompt, so a host that starts
-- again before claude printed anything sends the same message.
ALTER TABLE agent_sessions ADD COLUMN prompt_images TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE agent_sessions DROP COLUMN prompt_images;
