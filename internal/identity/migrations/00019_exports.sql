-- +goose Up
-- A copy of everything Pulse holds about an organization, asked for by one
-- of its owners. The files are in the file store: a row says where a copy
-- stands, and it's kept as the record that we gave it out.
CREATE TABLE exports (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL REFERENCES organizations (id) ON DELETE CASCADE,
    requested_by uuid NOT NULL,
    email        text NOT NULL,
    status       text NOT NULL DEFAULT 'requested'
        CHECK (status IN ('requested', 'running', 'ready', 'expired', 'failed')),
    requested_at timestamptz NOT NULL DEFAULT now(),
    ready_at     timestamptz,
    expires_at   timestamptz,
    file         text,
    bytes        bigint,
    sha256       text,
    error        text
);

-- One copy is made at a time, for each organization.
CREATE UNIQUE INDEX exports_one_at_a_time ON exports (tenant_id)
    WHERE status IN ('requested', 'running');
CREATE INDEX exports_recent_idx ON exports (tenant_id, requested_at);

ALTER TABLE exports ENABLE ROW LEVEL SECURITY;
ALTER TABLE exports FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON exports
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

ALTER TABLE workflow_starts
    DROP CONSTRAINT workflow_starts_workflow_check,
    ADD CONSTRAINT workflow_starts_workflow_check
        CHECK (workflow IN ('onboarding', 'offboarding', 'erasure', 'export'));

-- +goose Down
DELETE FROM workflow_starts WHERE workflow = 'export';
ALTER TABLE workflow_starts
    DROP CONSTRAINT workflow_starts_workflow_check,
    ADD CONSTRAINT workflow_starts_workflow_check
        CHECK (workflow IN ('onboarding', 'offboarding', 'erasure'));
DROP TABLE exports;
