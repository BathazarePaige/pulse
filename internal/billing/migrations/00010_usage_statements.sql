-- +goose Up
-- Every usage statement metering sent us, once each: what a closed period
-- used, and what we billed for it. A statement that comes again finds its
-- row, and bills nothing.
CREATE TABLE usage_statements (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    meter        text NOT NULL,
    period_start timestamptz NOT NULL,
    period_end   timestamptz NOT NULL,
    used         bigint NOT NULL,
    included     bigint NOT NULL,
    amount       bigint NOT NULL,
    currency     text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at   timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, meter, period_start)
);

ALTER TABLE usage_statements ENABLE ROW LEVEL SECURITY;
ALTER TABLE usage_statements FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON usage_statements
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

REVOKE UPDATE, DELETE ON usage_statements FROM billing_app;

-- +goose Down
DROP TABLE usage_statements;
