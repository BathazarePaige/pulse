-- +goose Up
-- Where each organization is in its life. Identity owns organizations, so it
-- owns this too, and every service asks identity rather than keeping a guess.
ALTER TABLE organizations
    ADD COLUMN state text NOT NULL DEFAULT 'active' CHECK (state IN
        ('setting_up', 'active', 'suspended', 'closing', 'closed', 'expired', 'failed')),
    ADD COLUMN state_changed_at timestamptz NOT NULL DEFAULT now(),
    ADD COLUMN kept_until timestamptz; -- while it's closed: when its grace period ends

-- Billing's word on suspension was a table of its own. Now it's a state.
UPDATE organizations o SET state = 'suspended', state_changed_at = s.changed_at
FROM standings s WHERE s.organization_id = o.id AND s.suspended;
DROP TABLE standings;

-- From now on, an organization starts out being set up.
ALTER TABLE organizations ALTER COLUMN state SET DEFAULT 'setting_up';

-- Every move an organization has made: from where, to where, why, and when.
CREATE TABLE organization_moves (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    from_state text NOT NULL,
    to_state   text NOT NULL,
    reason     text NOT NULL,
    at         timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE organization_moves ENABLE ROW LEVEL SECURITY;
ALTER TABLE organization_moves FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON organization_moves
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- A workflow we've decided to start, written in the same transaction as the
-- decision. The starter starts it, as often as it takes, and then deletes the
-- row. Like the outbox, it holds no tenant data and has no row policy.
CREATE TABLE workflow_starts (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    organization_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    workflow        text NOT NULL CHECK (workflow IN ('onboarding', 'offboarding')),
    reason          text NOT NULL DEFAULT '',
    due_at          timestamptz NOT NULL DEFAULT now(),
    attempts        int NOT NULL DEFAULT 0,
    error           text NOT NULL DEFAULT ''
);
CREATE INDEX workflow_starts_due_idx ON workflow_starts (due_at);

-- +goose Down
DROP TABLE workflow_starts;
DROP TABLE organization_moves;
CREATE TABLE standings (
    organization_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    suspended       boolean NOT NULL,
    changed_at      timestamptz NOT NULL
);
INSERT INTO standings SELECT id, state = 'suspended', state_changed_at FROM organizations;
ALTER TABLE organizations DROP COLUMN kept_until, DROP COLUMN state_changed_at, DROP COLUMN state;
