-- +goose Up
-- Requests that came with an Idempotency-Key, and what we answered. A key is
-- written in the same transaction as the monitor it created, so both are
-- here, or neither is. It's tenant data: the answer is the monitor itself.
CREATE TABLE idempotency_keys (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id   uuid NOT NULL,
    -- The caller's key: theirs to choose, so it's only unique inside their organization.
    key         text NOT NULL,
    -- A hash of the request, so the same key with another request is refused.
    fingerprint bytea NOT NULL,
    -- The answer, as JSON, so a retry gets exactly what the first one got.
    response    bytea,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

ALTER TABLE idempotency_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE idempotency_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON idempotency_keys
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE idempotency_keys;
