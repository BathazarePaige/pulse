-- +goose Up
-- How an organization's people log in through its own identity provider. There's
-- one connection per organization. The client secret is stored as it is for now,
-- and a later episode encrypts it with a key of the tenant's own.
CREATE TABLE sso_connections (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL UNIQUE REFERENCES organizations (id) ON DELETE CASCADE,
    issuer          text NOT NULL,
    client_id       text NOT NULL,
    client_secret   text NOT NULL,
    -- The role somebody gets at their first login: a built-in one by its name,
    -- or one of the organization's own by its ID, as on a member.
    default_role    text,
    default_role_id uuid,
    -- When true, a password doesn't open this organization. Only an owner's does.
    enforced        boolean NOT NULL DEFAULT false,
    created_at      timestamptz NOT NULL DEFAULT now(),
    CONSTRAINT sso_connections_role_fkey
        FOREIGN KEY (tenant_id, default_role_id) REFERENCES roles (tenant_id, id),
    CONSTRAINT sso_connections_one_role CHECK (num_nonnulls(default_role, default_role_id) = 1)
);

-- Who one of our users is at a provider. The subject is the provider's own ID
-- for a person. It never changes, and an email address does.
CREATE TABLE sso_identities (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    issuer     text NOT NULL,
    subject    text NOT NULL,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, issuer, subject)
);

ALTER TABLE sso_connections ENABLE ROW LEVEL SECURITY;
ALTER TABLE sso_connections FORCE ROW LEVEL SECURITY;
ALTER TABLE sso_identities ENABLE ROW LEVEL SECURITY;
ALTER TABLE sso_identities FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON sso_connections
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY tenant_isolation ON sso_identities
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE sso_identities;
DROP TABLE sso_connections;
