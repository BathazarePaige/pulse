package billing

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"go.temporal.io/sdk/testsuite"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/billing/pay"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/money"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Every started thousand is a whole one, at twenty cents, and the money is
// never rounded.
func TestOverage(t *testing.T) {
	pro := MeterPrice{Per: 1000, Amount: money.New(20, money.USD)}
	tests := []struct {
		name           string
		used, included int64
		price          MeterPrice
		over, blocks   int64
		cents          int64
		err            error
	}{
		{"under the allowance", 999_999, 1_000_000, pro, 0, 0, 0, nil},
		{"exactly the allowance", 1_000_000, 1_000_000, pro, 0, 0, 0, nil},
		{"one check over", 1_000_001, 1_000_000, pro, 1, 1, 20, nil},
		{"exact thousands", 1_002_000, 1_000_000, pro, 2000, 2, 40, nil},
		{"one past them", 1_002_001, 1_000_000, pro, 2001, 3, 60, nil},
		{"ten billion over", 10_001_000_000, 1_000_000, pro, 10e9, 10e6, 200e6, nil},
		{"too big to hold", math.MaxInt64, 0, MeterPrice{Per: 1, Amount: money.New(20, money.USD)},
			math.MaxInt64, math.MaxInt64, 0, money.ErrOverflow},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			over, blocks, amount, err := Overage(tt.used, tt.included, tt.price)
			got := []int64{over, blocks, amount.Amount}
			if !slices.Equal(got, []int64{tt.over, tt.blocks, tt.cents}) || !errors.Is(err, tt.err) {
				t.Fatalf("got %v and %v, want %d over, %d blocks, %d cents, and %v",
					got, err, tt.over, tt.blocks, tt.cents, tt.err)
			}
		})
	}
}

// statement is metering's statement of org's period, with used checks of a
// million included.
func statement(t *testing.T, org uuid.UUID, sub Subscription, used int64) events.Event {
	t.Helper()
	payload, err := proto.Marshal(&meteringv1.Statement{
		Meter: "checks", PeriodStart: timestamppb.New(sub.Start), PeriodEnd: timestamppb.New(sub.End),
		PlanId: "pro", Used: used, Included: 1_000_000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{ID: uuid.NewV7(), Type: events.PeriodClosed, Tenant: org, Payload: payload}
}

// usage is billing's consumer of statements, without a NATS connection.
func usage(s *Store) *events.Consumer {
	stated := func(ctx context.Context, tx pgx.Tx, e events.Event) error {
		_, _, err := s.Stated(ctx, tx, e)
		return err
	}
	return events.NewConsumer(nil, s.db, "billing-usage", events.PeriodClosed, stated,
		slog.New(slog.DiscardHandler))
}

// A statement delivered twice, and then sent again under a new ID, is one
// pending charge: sixty one checks over is one started thousand.
func TestStatementIsChargedOnce(t *testing.T) {
	s := newStore(t)
	acme := paying(t, s)
	org, _ := tenant.From(acme)
	sub, err := s.Subscription(acme)
	if err != nil {
		t.Fatal(err)
	}
	e := statement(t, org, sub, 1_000_061)
	again := e
	again.ID = uuid.NewV7()
	for _, e := range []events.Event{e, e, again} {
		if _, err := usage(s).Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	if got := owed(t, s, acme); len(got) != 2 || got[1] != 20 {
		t.Fatalf("owes %v, want the period, and one charge of 20 cents", got)
	}
}

// A period ends, and its invoice waits for the usage. Stated in time, the
// checks over are on it. Never stated, it goes out after two hours without.
func TestInvoiceWaitsForUsage(t *testing.T) {
	tests := []struct {
		name   string
		stated bool
		total  int64
	}{
		{"stated", true, 2900 + 2900 + 20},
		{"never stated", false, 2900 + 2900},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newStore(t)
			acme := paying(t, s)
			org, _ := tenant.From(acme)
			sub, err := s.Subscription(acme)
			if err != nil {
				t.Fatal(err)
			}
			var suite testsuite.WorkflowTestSuite
			env := suite.NewTestWorkflowEnvironment()
			provider := &fakeProvider{store: s, outcome: pay.Succeeded}
			env.RegisterActivity(&Activities{store: s, provider: provider, schedule: weeks})
			ends := sub.End.Sub(env.Now())
			env.RegisterDelayedCallback(func() {
				if !tt.stated {
					return
				}
				if _, err := usage(s).Handle(acme, statement(t, org, sub, 1_000_061)); err != nil {
					t.Error(err)
				}
				env.SignalWorkflow(SignalUsage, sub.End)
			}, ends+time.Hour)
			env.RegisterDelayedCallback(env.CancelWorkflow, ends+3*time.Hour)
			env.ExecuteWorkflow(Lifecycle, snapshot(org, sub))

			if got := billed(t, s, acme); len(got) != 1 || got[0] != tt.total {
				t.Fatalf("billed %v, want one invoice of %d", got, tt.total)
			}
		})
	}
}
