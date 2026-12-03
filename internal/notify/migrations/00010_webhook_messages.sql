-- +goose Up
-- Something an organization's systems hear about. Its ID and its body never
-- change, however often it's sent, so a receiver can tell a message it has
-- seen before.
CREATE TABLE webhook_messages (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    type       text NOT NULL,
    body       bytea NOT NULL, -- the exact bytes we sign and send
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One message, for one endpoint.
CREATE TABLE webhook_deliveries (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id   uuid NOT NULL,
    message_id  uuid NOT NULL REFERENCES webhook_messages ON DELETE CASCADE,
    endpoint_id uuid NOT NULL REFERENCES webhook_endpoints ON DELETE CASCADE,
    status      text NOT NULL DEFAULT 'pending'
        CHECK (status IN ('pending', 'delivered', 'failed')),
    attempts    integer NOT NULL DEFAULT 0,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (message_id, endpoint_id)
);

CREATE INDEX webhook_deliveries_endpoint_idx ON webhook_deliveries (tenant_id, endpoint_id, id DESC);

-- Every try at a delivery, and how it went: the log a customer reads.
CREATE TABLE webhook_attempts (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id   uuid NOT NULL,
    delivery_id uuid NOT NULL REFERENCES webhook_deliveries ON DELETE CASCADE,
    at          timestamptz NOT NULL,
    status_code integer, -- NULL when no answer came
    took_ms     integer NOT NULL,
    response    text,    -- the first bytes of the answer
    error       text     -- why there was no answer
);

CREATE INDEX webhook_attempts_delivery_idx ON webhook_attempts (tenant_id, delivery_id, id);

ALTER TABLE webhook_messages ENABLE ROW LEVEL SECURITY;
ALTER TABLE webhook_messages FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_messages
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
ALTER TABLE webhook_deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE webhook_deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_deliveries
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
ALTER TABLE webhook_attempts ENABLE ROW LEVEL SECURITY;
ALTER TABLE webhook_attempts FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_attempts
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- What's due to be sent, for every organization at once: only IDs and times,
-- so no row policy, like notify's sends. leased_until says a sender has it.
CREATE TABLE webhook_queue (
    delivery_id  uuid PRIMARY KEY REFERENCES webhook_deliveries ON DELETE CASCADE,
    tenant_id    uuid NOT NULL,
    endpoint_id  uuid NOT NULL,
    due_at       timestamptz NOT NULL,
    leased_until timestamptz
);

CREATE INDEX webhook_queue_due_idx ON webhook_queue (due_at);

-- +goose Down
DROP TABLE webhook_queue;
DROP TABLE webhook_attempts;
DROP TABLE webhook_deliveries;
DROP TABLE webhook_messages;
