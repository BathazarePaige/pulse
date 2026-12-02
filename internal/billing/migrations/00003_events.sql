-- +goose Up
-- Every event a consumer in billing has handled, written in the same
-- transaction as the consumer's own work.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- And the events billing publishes, written with the change they describe.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

REVOKE UPDATE, DELETE ON outbox FROM billing_app;
GRANT UPDATE (published_at) ON outbox TO billing_app;

-- +goose Down
DROP TABLE outbox;
DROP TABLE processed_events;
