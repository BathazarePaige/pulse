-- name: InvoiceForPeriod :one
SELECT * FROM invoices WHERE tenant_id = $1 AND subscription_id = $2 AND period_start = $3;

-- name: DraftInvoice :one
INSERT INTO invoices (tenant_id, subscription_id, status, period_start, period_end, currency)
VALUES ($1, $2, 'draft', $3, $4, $5)
RETURNING *;

-- name: MoveCharges :many
-- Everything the subscription owes moves onto the invoice: off one table and
-- onto the other, in one statement.
WITH moved AS (
    DELETE FROM pending_charges AS c
    WHERE c.tenant_id = sqlc.arg(tenant_id) AND c.subscription_id = sqlc.arg(subscription_id)
    RETURNING c.*
)
INSERT INTO invoice_lines (tenant_id, invoice_id, description, amount, currency)
SELECT tenant_id, sqlc.arg(invoice_id), description, amount, currency FROM moved ORDER BY id
RETURNING *;

-- name: FinalizeInvoice :one
UPDATE invoices
SET status = 'open', number = next_invoice_number(), total = $3, finalized_at = now()
WHERE tenant_id = $1 AND id = $2 AND status = 'draft'
RETURNING *;

-- name: ListInvoices :many
SELECT * FROM invoices WHERE tenant_id = $1 ORDER BY id DESC;

-- name: GetInvoice :one
SELECT * FROM invoices WHERE tenant_id = $1 AND id = $2;

-- name: LockInvoice :one
SELECT * FROM invoices WHERE tenant_id = $1 AND id = $2 FOR UPDATE;

-- name: InvoiceLines :many
SELECT * FROM invoice_lines WHERE tenant_id = $1 AND invoice_id = $2 ORDER BY id;

-- name: MarkPaid :one
-- Only an open invoice can be paid. Nothing comes back for any other.
UPDATE invoices SET status = 'paid', paid_at = sqlc.arg(at), payment_id = sqlc.arg(payment_id)
WHERE tenant_id = $1 AND id = $2 AND status = 'open'
RETURNING *;

-- name: CountAttempt :one
-- A failed try at an open invoice, counted once. Nothing comes back for a try
-- that's counted already, or an invoice that isn't open.
UPDATE invoices SET attempts = sqlc.arg(attempt)
WHERE tenant_id = $1 AND id = $2 AND status = 'open' AND attempts < sqlc.arg(attempt)
RETURNING *;

-- name: WriteOff :one
-- We gave up on an open invoice.
UPDATE invoices SET status = 'uncollectible'
WHERE tenant_id = $1 AND id = $2 AND status = 'open'
RETURNING *;
