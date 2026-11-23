-- +goose Up
-- The last auto-merge check fuda ran for a recorded branch. check_sha is the
-- branch tip it ran for; empty means no check ran. A result applies only to
-- that tip and is never carried over to another one.
ALTER TABLE task_branches ADD COLUMN check_sha TEXT NOT NULL DEFAULT '';
ALTER TABLE task_branches ADD COLUMN check_outcome TEXT NOT NULL DEFAULT '';
ALTER TABLE task_branches ADD COLUMN check_reason TEXT NOT NULL DEFAULT '';
ALTER TABLE task_branches ADD COLUMN check_command TEXT NOT NULL DEFAULT '';
ALTER TABLE task_branches ADD COLUMN check_exit_code INTEGER NOT NULL DEFAULT 0;
ALTER TABLE task_branches ADD COLUMN check_log TEXT NOT NULL DEFAULT '';
ALTER TABLE task_branches ADD COLUMN check_finished_at TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE task_branches DROP COLUMN check_finished_at;
ALTER TABLE task_branches DROP COLUMN check_log;
ALTER TABLE task_branches DROP COLUMN check_exit_code;
ALTER TABLE task_branches DROP COLUMN check_command;
ALTER TABLE task_branches DROP COLUMN check_reason;
ALTER TABLE task_branches DROP COLUMN check_outcome;
ALTER TABLE task_branches DROP COLUMN check_sha;
