-- +goose Up
-- reject_reason: why the owner rejected a suggestion, kept only while it is
-- rejected. It may state a condition under which the idea would be accepted.
ALTER TABLE refine_suggestions ADD COLUMN reject_reason TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE refine_suggestions DROP COLUMN reject_reason;
