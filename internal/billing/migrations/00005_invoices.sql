-- +goose Up
-- An invoice is what an organization owes for one period, as a document. Once
-- it's finalized, nothing on it changes: a mistake is corrected by a credit note.
CREATE TABLE invoices (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL,
    subscription_id uuid NOT NULL,
    -- Ours, and in order, with no gaps. It's given when the invoice is finalized.
    number          bigint UNIQUE,
    status          text NOT NULL CHECK (status IN ('draft', 'open', 'paid', 'void', 'uncollectible')),
    period_start    timestamptz NOT NULL,
    period_end      timestamptz NOT NULL,
    total           bigint NOT NULL DEFAULT 0,
    currency        text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- The provider's payment, once it's paid.
    payment_id      text,
    created_at      timestamptz NOT NULL DEFAULT now(),
    finalized_at    timestamptz,
    paid_at         timestamptz,
    CHECK ((status = 'draft') = (number IS NULL)),
    -- One invoice per period of a subscription.
    UNIQUE (tenant_id, subscription_id, period_start),
    UNIQUE (tenant_id, id),
    FOREIGN KEY (tenant_id, subscription_id) REFERENCES subscriptions (tenant_id, id)
);

-- Every line of an invoice, moved here from what was pending. Written once.
CREATE TABLE invoice_lines (
    id          uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id   uuid NOT NULL,
    invoice_id  uuid NOT NULL,
    description text NOT NULL,
    amount      bigint NOT NULL,
    currency    text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    FOREIGN KEY (tenant_id, invoice_id) REFERENCES invoices (tenant_id, id)
);

ALTER TABLE invoices ENABLE ROW LEVEL SECURITY;
ALTER TABLE invoices FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoices
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

ALTER TABLE invoice_lines ENABLE ROW LEVEL SECURITY;
ALTER TABLE invoice_lines FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON invoice_lines
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- A line is never changed or taken off, and an invoice is never deleted.
REVOKE UPDATE, DELETE ON invoice_lines FROM billing_app;
REVOKE DELETE ON invoices FROM billing_app;

-- The last invoice number we gave. It's ours, the seller's, so it has no tenant:
-- one row, which the service can't read or write.
CREATE TABLE invoice_numbers (
    one  boolean PRIMARY KEY DEFAULT true CHECK (one),
    last bigint NOT NULL
);
INSERT INTO invoice_numbers (last) VALUES (0);
REVOKE ALL ON invoice_numbers FROM billing_app;

-- The next number, taken inside the caller's transaction. The row stays locked
-- until it commits, and a rollback gives the number back.
-- +goose StatementBegin
CREATE FUNCTION next_invoice_number() RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
    UPDATE invoice_numbers SET last = last + 1 RETURNING last;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION next_invoice_number FROM PUBLIC;
GRANT EXECUTE ON FUNCTION next_invoice_number TO billing_app;

-- +goose Down
DROP FUNCTION next_invoice_number;
DROP TABLE invoice_numbers;
DROP TABLE invoice_lines;
DROP TABLE invoices;
