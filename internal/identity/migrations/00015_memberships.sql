-- +goose Up
-- Which organizations each person is in. members answers that per tenant, and
-- only per tenant. This is the other way round: a person, and their places.
-- It holds IDs and a role name, nothing else, so it can't be used to read more.
CREATE TABLE memberships (
    id        uuid PRIMARY KEY DEFAULT uuidv7(),
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    role      text NOT NULL,
    UNIQUE (user_id, tenant_id)
);

-- Everybody who's in an organization today, before any policy is on. members
-- and roles are under FORCE, so the migration reads them without it, just this once.
ALTER TABLE members NO FORCE ROW LEVEL SECURITY;
ALTER TABLE roles NO FORCE ROW LEVEL SECURITY;
INSERT INTO memberships (user_id, tenant_id, role)
SELECT m.user_id, m.tenant_id, coalesce(m.role, r.name)
FROM members m LEFT JOIN roles r ON r.tenant_id = m.tenant_id AND r.id = m.role_id
WHERE m.user_id IS NOT NULL;
ALTER TABLE roles FORCE ROW LEVEL SECURITY;
ALTER TABLE members FORCE ROW LEVEL SECURITY;

-- Two ways in. An organization sees and writes its own rows, the way every
-- tenant table works, and no tenant set is an error. A person reads their own
-- rows and nobody else's: as the nil tenant, which owns nothing, and as themselves.
ALTER TABLE memberships ENABLE ROW LEVEL SECURITY;
ALTER TABLE memberships FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON memberships
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
CREATE POLICY own_memberships ON memberships FOR SELECT
    USING (user_id = nullif(current_setting('app.user_id', true), '')::uuid);

-- The database keeps it in step with members, in the same transaction, so no
-- code path can forget: sign-up, an invitation, a first SSO login, a new role,
-- a removal.
-- +goose StatementBegin
CREATE FUNCTION keep_memberships() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP <> 'INSERT' AND OLD.user_id IS NOT NULL THEN
        DELETE FROM memberships WHERE user_id = OLD.user_id AND tenant_id = OLD.tenant_id;
    END IF;
    IF TG_OP <> 'DELETE' AND NEW.user_id IS NOT NULL THEN
        INSERT INTO memberships (user_id, tenant_id, role)
        SELECT NEW.user_id, NEW.tenant_id, coalesce(NEW.role, r.name)
        FROM (SELECT 1) one
        LEFT JOIN roles r ON r.tenant_id = NEW.tenant_id AND r.id = NEW.role_id;
    END IF;
    RETURN NULL;
END $$;
-- +goose StatementEnd
CREATE TRIGGER keep_memberships AFTER INSERT OR UPDATE OR DELETE ON members
    FOR EACH ROW EXECUTE FUNCTION keep_memberships();

-- How each session was started, so a switch can't get past an organization's
-- own rules: through a password or through single sign-on, and whether a
-- second factor was checked.
ALTER TABLE sessions
    ADD COLUMN via text NOT NULL DEFAULT 'password' CHECK (via IN ('password', 'sso')),
    ADD COLUMN second_factor boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE sessions DROP COLUMN second_factor, DROP COLUMN via;
DROP TRIGGER keep_memberships ON members;
DROP FUNCTION keep_memberships();
DROP TABLE memberships;
