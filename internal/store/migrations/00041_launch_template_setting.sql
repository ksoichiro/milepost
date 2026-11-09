-- +goose Up
-- The server-wide Launch template (settings key agent_launch_template) replaces
-- the Prompt of agent auto start. A Prompt the owner changed from the old
-- built-in text moves over, so their automatic starts keep their wording; the
-- old text itself is dropped so that the new built-in one applies.
INSERT OR IGNORE INTO settings (key, value, updated_by, updated_at)
SELECT 'agent_launch_template', json_extract(value, '$.prompt'), updated_by, updated_at
FROM settings
WHERE key = 'agent_auto_start'
  AND json_valid(value)
  AND trim(COALESCE(json_extract(value, '$.prompt'), '')) <> ''
  AND trim(json_extract(value, '$.prompt')) <> '{id} をやって';

UPDATE settings SET value = json_remove(value, '$.prompt')
WHERE key = 'agent_auto_start' AND json_valid(value);

-- +goose Down
-- The Prompt cannot be restored, and the old code defaults a missing one.
DELETE FROM settings WHERE key = 'agent_launch_template';
