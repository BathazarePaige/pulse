-- +goose Up
-- The events monitor has decided to publish. It's identity's outbox, in this
-- database: a row is written in the same transaction as the change it
-- describes, and a relay publishes it afterwards.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

-- No row policy, on purpose: the relay publishes for every tenant. The service
-- may add a row and mark it published, and nothing else.
REVOKE UPDATE, DELETE ON outbox FROM monitor_app;
GRANT UPDATE (published_at) ON outbox TO monitor_app;

-- +goose Down
DROP TABLE outbox;
