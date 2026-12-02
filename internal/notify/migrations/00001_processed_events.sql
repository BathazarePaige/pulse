-- +goose Up
-- Every event a consumer in this service has handled. The row is written in the
-- same transaction as the handler's own work, so the two can't disagree.
-- Like an outbox, it's plumbing: no tenant policy, and no query of ours reads it.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- +goose Down
DROP TABLE processed_events;
