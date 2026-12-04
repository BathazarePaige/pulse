-- +goose Up
-- The trace an event was written in, as a W3C traceparent, so the relay sends
-- it on with the event. Empty for an event written outside any trace.
ALTER TABLE outbox ADD COLUMN trace text NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE outbox DROP COLUMN trace;
