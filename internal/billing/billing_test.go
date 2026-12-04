package billing

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"google.golang.org/protobuf/proto"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/rpc"
	"github.com/dev-marker/pulse/internal/platform/rpc/rpctest"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/tenant/tenanttest"
)

// owed is everything an organization owes so far.
func owed(t *testing.T, s *Store, ctx context.Context) []int64 {
	t.Helper()
	var amounts []int64
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		rows, _ := tx.Query(ctx, "SELECT amount FROM pending_charges ORDER BY id")
		var err error
		amounts, err = pgx.CollectRows(rows, pgx.RowTo[int64])
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return amounts
}

// A subscription through the handler: a trial, paying, a move up, a move down,
// a cancel and its undo. And another organization sees none of it.
func TestSubscriptionLifecycle(t *testing.T) {
	s := newStore(t)
	h := NewHandler(s, nil, "")
	acme, e := signUp(t, s)
	globex, _ := signUp(t, s)
	if _, err := trials(s).Handle(t.Context(), e); err != nil {
		t.Fatal(err)
	}

	started, err := s.Apply(acme, TrialConverted, time.Now().UTC())
	if err != nil || started.Status != Active {
		t.Fatalf("got %v, %v, want it active", started, err)
	}
	preview, err := h.PreviewChange(acme, &billingv1.PreviewChangeRequest{PriceId: "business-monthly-2026"})
	if err != nil {
		t.Fatal(err)
	}
	changed, err := h.ChangePrice(acme, &billingv1.ChangePriceRequest{PriceId: "business-monthly-2026"})
	if err != nil || changed.GetSubscription().GetPlanId() != "business" {
		t.Fatalf("got %v, %v, want Business", changed, err)
	}
	// A moment after the preview, the change costs the same, to the cent.
	if !proto.Equal(preview.GetChange().GetTotal(), changed.GetChange().GetTotal()) {
		t.Fatalf("previewed %v, and the change cost %v", preview.GetChange(), changed.GetChange())
	}
	if got := owed(t, s, acme); len(got) != 3 || got[0] != 2900 || got[1] >= 0 || got[2] <= 0 {
		t.Fatalf("owes %v, want Pro, a credit, and a charge", got)
	}

	down, err := h.ChangePrice(acme, &billingv1.ChangePriceRequest{PriceId: "pro-monthly-2026"})
	if sub := down.GetSubscription(); err != nil || sub.GetPlanId() != "business" ||
		sub.GetNextPriceId() != "pro-monthly-2026" {
		t.Fatalf("got %v, %v, want Business until the period ends, then Pro", sub, err)
	}
	if got := owed(t, s, acme); len(got) != 3 {
		t.Fatalf("owes %v after a move down, want nothing new", got)
	}

	canceled, err := h.CancelSubscription(acme, &billingv1.CancelSubscriptionRequest{})
	if err != nil || !canceled.GetSubscription().GetCancelAtPeriodEnd() {
		t.Fatalf("got %v, %v, want it to stop when the period ends", canceled, err)
	}
	_, err = h.CancelSubscription(acme, &billingv1.CancelSubscriptionRequest{})
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Fatalf("canceled twice: got %v, want failed_precondition", err)
	}
	kept, err := h.UndoCancel(acme, &billingv1.UndoCancelRequest{})
	if err != nil || kept.GetSubscription().GetCancelAtPeriodEnd() {
		t.Fatalf("got %v, %v, want it to carry on", kept, err)
	}

	// Globex has no subscription of its own, and can't reach Acme's.
	_, err = h.GetSubscription(globex, &billingv1.GetSubscriptionRequest{})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("Globex reads %v, want not_found", err)
	}
	_, err = h.CancelSubscription(globex, &billingv1.CancelSubscriptionRequest{})
	if connect.CodeOf(err) != connect.CodeNotFound {
		t.Fatalf("Globex cancels %v, want not_found", err)
	}
}

// The service reads the catalog, and can't change a price somebody pays.
func TestCatalogIsReadOnly(t *testing.T) {
	s := newStore(t)
	plans, err := NewHandler(s, nil, "").ListPlans(t.Context(), &billingv1.ListPlansRequest{})
	if err != nil || len(plans.GetPlans()) != 3 {
		t.Fatalf("got %v, %v, want three plans", plans, err)
	}
	_, err = s.db.Exec(t.Context(), "UPDATE prices SET amount = 1 WHERE id = 'pro-monthly-2026'")
	var pgErr *pgconn.PgError
	if !errors.As(err, &pgErr) || pgErr.Code != "42501" {
		t.Fatalf("got %v, want permission denied", err)
	}
}

// Tenant a tries every way to reach tenant b's rows, in every tenant table.
func TestTenantTablesDoNotLeak(t *testing.T) {
	s := newStore(t)
	tables := map[string]string{
		"subscriptions": `INSERT INTO subscriptions
				(tenant_id, price_id, status, current_period_start, current_period_end)
			VALUES ($1, 'pro-monthly-2026', 'active', now(), now() + interval '1 month') RETURNING id`,
		// A charge needs a subscription of the same tenant, so the statement makes one first.
		"pending_charges": `WITH s AS (
				INSERT INTO subscriptions
					(tenant_id, price_id, status, current_period_start, current_period_end)
				VALUES ($1, 'pro-monthly-2026', 'canceled', now(), now() + interval '1 month') RETURNING id)
			INSERT INTO pending_charges (tenant_id, subscription_id, description, amount, currency)
			SELECT $1, id, 'Pro', 2900, 'USD' FROM s RETURNING id`,
		"invoices": `WITH s AS (
				INSERT INTO subscriptions
					(tenant_id, price_id, status, current_period_start, current_period_end)
				VALUES ($1, 'pro-monthly-2026', 'canceled', now(), now() + interval '1 month') RETURNING id)
			INSERT INTO invoices (tenant_id, subscription_id, status, period_start, period_end, currency)
			SELECT $1, id, 'draft', now(), now() + interval '1 month', 'USD' FROM s RETURNING id`,
		"invoice_lines": `WITH s AS (
				INSERT INTO subscriptions
					(tenant_id, price_id, status, current_period_start, current_period_end)
				VALUES ($1, 'pro-monthly-2026', 'canceled', now(), now() + interval '1 month') RETURNING id),
			i AS (
				INSERT INTO invoices (tenant_id, subscription_id, status, period_start, period_end, currency)
				SELECT $1, id, 'draft', now(), now() + interval '1 month', 'USD' FROM s RETURNING id)
			INSERT INTO invoice_lines (tenant_id, invoice_id, description, amount, currency)
			SELECT $1, id, 'Pro', 2900, 'USD' FROM i RETURNING id`,
		"credits": `INSERT INTO credits (tenant_id, amount, remaining, currency, reason, granted_by)
			VALUES ($1, 2900, 2900, 'USD', 'a month', 'Bea Okafor') RETURNING id`,
		"customers": `INSERT INTO customers (tenant_id, customer_id, method_id)
			VALUES ($1, 'cus_test', 'pm_test') RETURNING id`,
		"usage_statements": `INSERT INTO usage_statements
				(tenant_id, meter, period_start, period_end, used, included, amount, currency)
			VALUES ($1, 'checks', now(), now(), 61, 0, 20, 'USD') RETURNING id`,
	}
	for table, insert := range tables {
		t.Run(table, func(t *testing.T) {
			acme, _ := signUp(t, s)
			globex, _ := signUp(t, s)
			a, _ := tenant.From(acme)
			b, _ := tenant.From(globex)
			tenanttest.NoLeak(t, s.db, table, insert, a, b)
		})
	}
}

// Every call billing offers must refuse a caller with no token, even the catalog.
func TestEveryCallNeedsAToken(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(authn.Keys{}))
	Mount(srv, nil, opts)
	MountStaff(srv, nil, opts)
	rpctest.RequireToken(t, srv, "pulse.billing.v1")
}

// Every call says who may make it, and every role gets what the contract says.
func TestPermissionMatrix(t *testing.T) {
	log := slog.New(slog.DiscardHandler)
	signer, staff := authn.NewSigner(authn.NewKey()), authn.NewStaffSigner(authn.NewKey())
	srv := server.New(log)
	opts := rpc.HandlerOptions(log, authn.NewVerifier(signer.Keys()).WithStaff(staff.Keys()))
	store := newStore(t)
	Mount(srv, NewHandler(store, nil, ""), opts)
	MountStaff(srv, NewStaffHandler(store), opts)
	rpctest.Matrix(t, srv, signer, "pulse.billing.v1")
	rpctest.StaffMatrix(t, srv, staff, "pulse.billing.v1")
}
