-- +goose Up
-- The events identity has decided to publish. A row is written in the same
-- transaction as the change it describes, and a relay publishes it afterwards.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

-- The relay only ever asks for the rows that still wait, oldest first.
CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

-- There's no row policy on this table, on purpose: the relay publishes for
-- every tenant. What protects it is that no query of ours reads it, and that
-- the service may add a row and mark it published, and nothing else.
REVOKE UPDATE, DELETE ON outbox FROM identity_app;
GRANT UPDATE (published_at) ON outbox TO identity_app;

-- +goose Down
DROP TABLE outbox;
