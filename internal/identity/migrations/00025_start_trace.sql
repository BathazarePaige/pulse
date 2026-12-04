-- +goose Up
-- The trace of the request that asked for a workflow, as a W3C traceparent,
-- so the workflow joins it when the starter gets to it a moment later.
ALTER TABLE workflow_starts ADD COLUMN trace text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE workflow_starts DROP COLUMN trace;
