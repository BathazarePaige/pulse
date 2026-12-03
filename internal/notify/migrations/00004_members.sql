-- +goose Up
-- Who's in each organization, from identity's events: our own copy, so
-- telling people never waits for identity. The newest word wins, and a member
-- who left keeps a row, so an older "joined" can't bring them back.
CREATE TABLE members (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    user_id    uuid NOT NULL,
    email      text NOT NULL,
    role       text NOT NULL,
    left_at    timestamptz,
    changed_at timestamptz NOT NULL,
    UNIQUE (tenant_id, user_id)
);

ALTER TABLE members ENABLE ROW LEVEL SECURITY;
ALTER TABLE members FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON members
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- Who to write to is the members' business now. What's left of a contact is
-- the organization's name.
ALTER TABLE contacts RENAME TO organizations;
ALTER TABLE organizations RENAME COLUMN organization TO name;
ALTER TABLE organizations DROP COLUMN email;

-- +goose Down
ALTER TABLE organizations ADD COLUMN email text NOT NULL DEFAULT '';
ALTER TABLE organizations RENAME COLUMN name TO organization;
ALTER TABLE organizations RENAME TO contacts;
DROP TABLE members;
