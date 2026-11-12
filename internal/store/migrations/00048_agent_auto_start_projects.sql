-- +goose Up
-- agent_auto_start: whether the scheduler may start agents on the project's
-- todo tasks on its own. It replaces project_ids in the server-wide
-- agent_auto_start setting, so the choice is made per project in Settings.
ALTER TABLE projects ADD COLUMN agent_auto_start INTEGER NOT NULL DEFAULT 0;

-- Carry the chosen projects over so the set of targets does not change.
UPDATE projects SET agent_auto_start = 1
WHERE id IN (
    SELECT j.value FROM settings AS st, json_each(json_extract(st.value, '$.project_ids')) AS j
    WHERE st.key = 'agent_auto_start' AND json_valid(st.value)
);

UPDATE settings SET value = json_remove(value, '$.project_ids')
WHERE key = 'agent_auto_start' AND json_valid(value);

-- +goose Down
-- project_ids is not restored: the column is dropped with its data.
ALTER TABLE projects DROP COLUMN agent_auto_start;
