package billing

import (
	"testing"
	"time"
	"uuid"

	"github.com/dev-marker/pulse/internal/billing/migrations"
	"github.com/dev-marker/pulse/internal/platform/erasure/erasuretest"
	"github.com/dev-marker/pulse/internal/platform/postgres/pgtest"
)

// What an organization leaves in billing: a subscription, a paid invoice with
// a line, a usage statement, a charge still to bill, its customer at the
// provider, and an event.
var seed = []string{
	`INSERT INTO subscriptions (tenant_id, price_id, status, current_period_start, current_period_end)
		VALUES ($1, 'pro-monthly-2026', 'canceled', now() - interval '1 month', now())`,
	`INSERT INTO invoices
		(tenant_id, subscription_id, number, status, period_start, period_end, total, currency)
		SELECT $1, id, next_invoice_number(), 'paid', current_period_start, current_period_end,
			2900, 'USD'
		FROM subscriptions WHERE tenant_id = $1`,
	`INSERT INTO invoice_lines (tenant_id, invoice_id, description, amount, currency)
		SELECT $1, id, 'Pro, monthly', 2900, 'USD' FROM invoices WHERE tenant_id = $1`,
	`INSERT INTO usage_statements
		(tenant_id, meter, period_start, period_end, used, included, amount, currency)
		VALUES ($1, 'checks', now() - interval '1 month', now(), 10, 5, 100, 'USD')`,
	`INSERT INTO pending_charges (tenant_id, subscription_id, description, amount, currency)
		SELECT $1, id, 'a credit', -100, 'USD' FROM subscriptions WHERE tenant_id = $1`,
	`INSERT INTO customers (tenant_id, customer_id, method_id) VALUES ($1, 'cus_1', 'pm_1')`,
	`INSERT INTO outbox (tenant_id, type, payload, published_at) VALUES ($1, 'test', '\x00', now())`,
}

// Every table is deleted or kept for a reason: the invoices stay, with the
// rows they point at, and nothing else of Acme's does.
func TestEveryTenantTableIsErased(t *testing.T) {
	db := pgtest.Open(t, "billing", migrations.FS)
	erasuretest.Covers(t, db, erasing)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	erasuretest.Seed(t, db, acme, seed...)
	erasuretest.Seed(t, db, globex, seed...)
	before := erasuretest.Count(t, db, globex)
	steps := NewSteps(NewStore(db, time.Hour, 0), nil, nil)
	for range 2 {
		if _, err := steps.Erase(t.Context(), acme); err != nil {
			t.Fatal(err)
		}
	}
	erasuretest.Erased(t, db, erasing, acme, globex, before)
	if left := erasuretest.Count(t, db, acme); left["invoices"] != 1 || left["invoice_lines"] != 1 {
		t.Fatalf("the invoice wasn't kept: %v", left)
	}
}
