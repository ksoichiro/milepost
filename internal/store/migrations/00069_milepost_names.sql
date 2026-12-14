-- +goose Up
-- The built-in actor names and the image reference type were renamed from
-- fuda to milepost. Rows written before the rename keep the old names unless
-- they are rewritten here: the code matches some of them (auto-merge jobs, the
-- auto actors that queries leave out) and the web UI shows the rest.
-- Only the exact built-in names are touched, so an actor the owner or an
-- agent chose is left alone.

UPDATE comments SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE activity SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE events SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE refinements SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE pull_requests SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE agent_jobs SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE task_branches SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE refine_analyses SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE relation_scans SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE inbox_sorts SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE agent_sessions SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE merge_reviews SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE ai_searches SET actor = CASE actor
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE actor END
WHERE actor IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

UPDATE settings SET updated_by = CASE updated_by
        WHEN 'fuda-auto-refine' THEN 'milepost-auto-refine'
        WHEN 'fuda-auto-merge' THEN 'milepost-auto-merge'
        WHEN 'fuda-auto-resume' THEN 'milepost-auto-resume'
        WHEN 'fuda-auto-start' THEN 'milepost-auto-start'
        WHEN 'fuda-agent-host' THEN 'milepost-agent-host'
        WHEN 'fuda-schedule' THEN 'milepost-schedule'
        WHEN 'fuda' THEN 'milepost'
        ELSE updated_by END
WHERE updated_by IN ('fuda-auto-refine', 'fuda-auto-merge', 'fuda-auto-resume', 'fuda-auto-start', 'fuda-agent-host', 'fuda-schedule', 'fuda');

-- Stored conversations hold images as {"type":"fuda_ref"} sources.
UPDATE agent_events SET payload = REPLACE(payload, 'fuda_ref', 'milepost_ref')
WHERE payload LIKE '%fuda_ref%';

-- +goose Down
-- The rewrite cannot be undone: the old and new rows are indistinguishable.
SELECT 1;
