-- +goose Up
-- Money we owe a customer: a credit our staff gave, for a reason, or what's
-- left when an invoice comes out below zero. The next invoices use it up, the
-- oldest first, and say so on a line of their own.
CREATE TABLE credits (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    amount     bigint NOT NULL CHECK (amount > 0),
    remaining  bigint NOT NULL CHECK (remaining BETWEEN 0 AND amount),
    currency   text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    reason     text NOT NULL CHECK (reason <> ''),
    granted_by text NOT NULL,
    granted_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX credits_left ON credits (tenant_id, granted_at) WHERE remaining > 0;

ALTER TABLE credits ENABLE ROW LEVEL SECURITY;
ALTER TABLE credits FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON credits
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- A credit is used up, never deleted, and what it was worth never changes.
REVOKE DELETE, TRUNCATE ON credits FROM billing_app;

-- +goose Down
DROP TABLE credits;
