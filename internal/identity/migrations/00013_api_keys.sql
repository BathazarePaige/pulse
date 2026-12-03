-- +goose Up
-- A key a program calls the public API with. It belongs to the organization,
-- not to whoever made it, so it keeps working when they leave.
CREATE TABLE api_keys (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    name         text NOT NULL,
    prefix       text NOT NULL UNIQUE, -- the part anybody may see: pulse_ and twelve letters
    secret_hash  bytea NOT NULL,       -- SHA-256 of the secret. The secret itself is never kept.
    old_hash     bytea,                -- the secret before a rotation, still good until old_until
    old_until    timestamptz,
    scopes       text[] NOT NULL,      -- what it may do: permissions, from the list roles use
    created_by   uuid NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    last_used_at timestamptz,
    expires_at   timestamptz,          -- NULL: until it's revoked
    revoked_at   timestamptz
);

ALTER TABLE api_keys ENABLE ROW LEVEL SECURITY;
ALTER TABLE api_keys FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON api_keys
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- A key arrives before anybody knows its tenant. This says which one it is,
-- the way a session's row does: a prefix and an organization, and no secret.
CREATE TABLE api_key_prefixes (
    prefix    text PRIMARY KEY,
    tenant_id uuid NOT NULL
);

-- +goose Down
DROP TABLE api_key_prefixes;
DROP TABLE api_keys;
