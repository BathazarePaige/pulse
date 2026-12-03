-- +goose Up
-- The end of a tenant's life. An erased organization keeps a tombstone: its
-- ID, when it was made, and when it was erased. Its name and slug go.
ALTER TABLE organizations
    DROP CONSTRAINT organizations_state_check,
    ADD CONSTRAINT organizations_state_check CHECK (state IN
        ('setting_up', 'active', 'suspended', 'closing', 'closed', 'expired', 'failed', 'erased'));

ALTER TABLE workflow_starts
    DROP CONSTRAINT workflow_starts_workflow_check,
    ADD CONSTRAINT workflow_starts_workflow_check
        CHECK (workflow IN ('onboarding', 'offboarding', 'erasure'));

-- What every service removed, what it kept and why, and when: evidence that
-- somebody will ask for, kept beside the tombstone.
CREATE TABLE erasures (
    organization_id uuid PRIMARY KEY REFERENCES organizations (id),
    finished_at     timestamptz NOT NULL DEFAULT now(),
    report          jsonb NOT NULL
);

-- Organizations that expired before today are erased like the ones after.
INSERT INTO workflow_starts (organization_id, workflow)
SELECT id, 'erasure' FROM organizations WHERE state = 'expired';

-- The service's role can't delete from its outbox. When an organization is
-- erased, this is the one way: the events it published, a batch at a time.
-- +goose StatementBegin
CREATE FUNCTION erase_outbox(tenant uuid, batch int) RETURNS int
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
    WITH gone AS (
        DELETE FROM outbox WHERE id IN (
            SELECT id FROM outbox
            WHERE tenant_id = tenant AND published_at IS NOT NULL
            LIMIT batch
        )
        RETURNING id
    )
    SELECT count(*)::integer FROM gone;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION erase_outbox FROM PUBLIC;
GRANT EXECUTE ON FUNCTION erase_outbox TO identity_app;

-- +goose Down
DROP FUNCTION erase_outbox;
DELETE FROM workflow_starts WHERE workflow = 'erasure';
DROP TABLE erasures;
ALTER TABLE workflow_starts
    DROP CONSTRAINT workflow_starts_workflow_check,
    ADD CONSTRAINT workflow_starts_workflow_check CHECK (workflow IN ('onboarding', 'offboarding'));
ALTER TABLE organizations
    DROP CONSTRAINT organizations_state_check,
    ADD CONSTRAINT organizations_state_check CHECK (state IN
        ('setting_up', 'active', 'suspended', 'closing', 'closed', 'expired', 'failed'));
