-- +goose Up
-- An invitation is a seat that's waiting for one address. We keep the SHA-256 of
-- the token in its link. Accepting deletes the row, so a link works once.
CREATE TABLE invitations (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    email      text NOT NULL,
    role       text,
    role_id    uuid,
    token_hash bytea NOT NULL,
    invited_by uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    -- One invitation per address. Inviting somebody again replaces it.
    UNIQUE (tenant_id, email),
    CONSTRAINT invitations_role_fkey
        FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id),
    CONSTRAINT invitations_one_role CHECK (num_nonnulls(role, role_id) = 1)
);

ALTER TABLE invitations ENABLE ROW LEVEL SECURITY;
ALTER TABLE invitations FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON invitations
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE invitations;
