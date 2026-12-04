-- +goose Up
-- Why an organization is suspended. Each hold has an owner who puts it on and
-- lifts it: billing for an unpaid invoice, our staff for abuse or a legal
-- order, the customer's own owner for a pause they asked for. An organization
-- is active again only when none is left.
CREATE TABLE holds (
    id        uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    kind      text NOT NULL CHECK (kind IN ('unpaid', 'abuse', 'legal', 'requested')),
    reason    text NOT NULL CHECK (reason <> ''),
    placed_by text NOT NULL,
    placed_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, kind)
);

-- Until today, billing was the only reason to be suspended.
INSERT INTO holds (tenant_id, kind, reason, placed_by, placed_at)
SELECT id, 'unpaid', 'an invoice is unpaid', 'billing', state_changed_at
FROM organizations WHERE state = 'suspended';

ALTER TABLE holds ENABLE ROW LEVEL SECURITY;
ALTER TABLE holds FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON holds
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE holds;
