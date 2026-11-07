-- +goose Up
-- projects.refine_analysis_enabled: the weekly automatic analysis of past refine
-- blanks. refine_analyses holds one row per run and refine_suggestions the
-- instructions it proposed. Only approved suggestions reach the refine prompt.
ALTER TABLE projects ADD COLUMN refine_analysis_enabled INTEGER NOT NULL DEFAULT 1;

CREATE TABLE refine_analyses (
    id           TEXT PRIMARY KEY,
    project_id   TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    state        TEXT NOT NULL CHECK (state IN ('running', 'succeeded', 'failed')),
    trigger      TEXT NOT NULL CHECK (trigger IN ('manual', 'auto')),
    actor        TEXT NOT NULL,
    backend      TEXT NOT NULL DEFAULT '',
    period_days  INTEGER NOT NULL,
    max_runs     INTEGER NOT NULL,
    refinements  INTEGER NOT NULL DEFAULT 0,
    blanks       INTEGER NOT NULL DEFAULT 0,
    error        TEXT NOT NULL DEFAULT '',
    created_at   TEXT NOT NULL,
    finished_at  TEXT
);
CREATE INDEX refine_analyses_project ON refine_analyses(project_id, created_at);
-- One running analysis per project, enforced like one running refinement per task.
CREATE UNIQUE INDEX refine_analyses_one_running ON refine_analyses(project_id) WHERE state = 'running';

CREATE TABLE refine_suggestions (
    id          TEXT PRIMARY KEY,
    analysis_id TEXT NOT NULL REFERENCES refine_analyses(id) ON DELETE CASCADE,
    project_id  TEXT NOT NULL REFERENCES projects(id) ON DELETE CASCADE,
    text        TEXT NOT NULL,
    rationale   TEXT NOT NULL DEFAULT '',
    status      TEXT NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'approved', 'rejected')),
    decided_at  TEXT,
    created_at  TEXT NOT NULL
);
CREATE INDEX refine_suggestions_analysis ON refine_suggestions(analysis_id);
CREATE INDEX refine_suggestions_project ON refine_suggestions(project_id, status);

-- +goose Down
DROP TABLE refine_suggestions;
DROP TABLE refine_analyses;
ALTER TABLE projects DROP COLUMN refine_analysis_enabled;
