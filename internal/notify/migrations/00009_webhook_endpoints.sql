-- +goose Up
-- Where an organization wants its own systems told what happens: a URL of its
-- choosing, the event types it wants, and the secret we sign with.
CREATE TABLE webhook_endpoints (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id     uuid NOT NULL,
    url           text NOT NULL,
    description   text NOT NULL DEFAULT '',
    types         text[] NOT NULL DEFAULT '{}', -- what it wants: none means every type
    -- Signing needs the secret itself, so it can't be hashed like a password.
    -- It's kept as it is, a secret at rest, until it's encrypted per tenant.
    secret        text NOT NULL,
    old_secret    text, -- the one before a rotation, still signed with until old_until
    old_until     timestamptz,
    disabled_at   timestamptz, -- NULL while it's on
    disabled_why  text,
    failing_since timestamptz, -- the first failed attempt since the last success
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE webhook_endpoints ENABLE ROW LEVEL SECURITY;
ALTER TABLE webhook_endpoints FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON webhook_endpoints
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE webhook_endpoints;
