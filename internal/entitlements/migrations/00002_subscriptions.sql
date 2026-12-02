-- +goose Up
-- Who is on what: each organization's plan and status, the way billing last
-- told us. It's our own copy, kept from billing's events, so an answer never
-- waits for billing. changed_at is when billing said it: the newest word wins.
CREATE TABLE subscriptions (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL UNIQUE,
    plan_id    text NOT NULL,
    status     text NOT NULL,
    changed_at timestamptz NOT NULL
);

ALTER TABLE subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE subscriptions FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON subscriptions
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- Every event a consumer in entitlements has handled, like in every service.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- And the events entitlements publishes, written with the change they describe.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

REVOKE UPDATE, DELETE ON outbox FROM entitlements_app;
GRANT UPDATE (published_at) ON outbox TO entitlements_app;

-- +goose Down
DROP TABLE outbox;
DROP TABLE processed_events;
DROP TABLE subscriptions;
