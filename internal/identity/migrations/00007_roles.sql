-- +goose Up
-- A role an organization made for itself: a name, and the permissions it carries.
-- Owner, admin and member aren't in here. Those three live in code.
CREATE TABLE roles (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id   uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    name        text NOT NULL,
    permissions text[] NOT NULL,
    created_at  timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, name),
    -- So another table can point at a role and its tenant together.
    UNIQUE (tenant_id, id)
);

-- A member has a built-in role by its name, or one of the organization's own
-- by its ID. Never both, and never neither.
--
-- Adding a foreign key makes Postgres check the rows that are already there,
-- as the table's owner. FORCE puts the owner under the row policy too, so the
-- owner steps out from under it until the constraints are in.
ALTER TABLE members NO FORCE ROW LEVEL SECURITY;
ALTER TABLE members
    ALTER COLUMN role DROP NOT NULL,
    ADD COLUMN role_id uuid,
    ADD CONSTRAINT members_role_fkey
        FOREIGN KEY (tenant_id, role_id) REFERENCES roles (tenant_id, id),
    ADD CONSTRAINT members_one_role CHECK (num_nonnulls(role, role_id) = 1);
ALTER TABLE members FORCE ROW LEVEL SECURITY;

ALTER TABLE roles ENABLE ROW LEVEL SECURITY;
ALTER TABLE roles FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON roles
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
ALTER TABLE members
    DROP CONSTRAINT members_one_role,
    DROP CONSTRAINT members_role_fkey,
    DROP COLUMN role_id,
    ALTER COLUMN role SET NOT NULL;
DROP TABLE roles;
