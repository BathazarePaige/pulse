-- +goose Up
-- The events notify publishes, written with the change they describe. Today
-- that's usage: one row for every email we send.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

REVOKE UPDATE, DELETE ON outbox FROM notify_app;
GRANT UPDATE (published_at) ON outbox TO notify_app;

-- +goose Down
DROP TABLE outbox;
