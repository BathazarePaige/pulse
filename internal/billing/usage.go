package billing

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/billing/db"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/money"
)

// A MeterPrice is what usage over the allowance costs: Amount for every Per
// units, and a block that's started counts as a whole one.
type MeterPrice struct {
	Per    int64
	Amount money.Money
}

// Overage is what using used units, when included are included, costs at
// price: the units over, the blocks they start, and the amount. We round the
// units up, to whole blocks, and never round money: a block costs the same
// for one unit or for all of them.
func Overage(used, included int64, price MeterPrice) (over, blocks int64, amount money.Money, err error) {
	amount = money.New(0, price.Amount.Currency)
	if over = used - included; over <= 0 {
		return 0, 0, amount, nil
	}
	blocks = over / price.Per
	if over%price.Per != 0 {
		blocks++
	}
	amount, err = price.Amount.Times(blocks)
	return over, blocks, amount, err
}

// Stated is how metering's statement of a closed period becomes a charge. The
// units over the allowance become one pending charge, and only once: a
// statement that comes again finds its row, and adds nothing. A trial's usage
// is never billed. It returns the subscription, and when the period ended.
func (s *Store) Stated(ctx context.Context, tx pgx.Tx, e events.Event) (Subscription, time.Time, error) {
	var st meteringv1.Statement
	if err := e.Decode(&st); err != nil {
		return Subscription{}, time.Time{}, err
	}
	start, end := st.GetPeriodStart().AsTime(), st.GetPeriodEnd().AsTime()
	q := s.q.WithTx(tx)
	row, err := q.GetSubscription(ctx, e.Tenant)
	if err != nil {
		return Subscription{}, end, err
	}
	sub, err := load(ctx, q, row)
	if err != nil {
		return sub, end, err
	}
	price, err := meterPrice(ctx, q, st.GetPlanId(), st.GetMeter())
	if err != nil {
		return sub, end, err
	}
	over, _, amount, err := Overage(st.GetUsed(), st.GetIncluded(), price)
	if err != nil {
		return sub, end, err
	}
	if sub.TrialEnd != nil && start.Before(*sub.TrialEnd) {
		amount.Amount = 0 // a trial costs nothing, whatever it used
	}
	n, err := q.AddStatement(ctx, db.AddStatementParams{
		TenantID: e.Tenant, Meter: st.GetMeter(), PeriodStart: start, PeriodEnd: end,
		Used: st.GetUsed(), Included: st.GetIncluded(), Amount: amount.Amount,
		Currency: string(amount.Currency),
	})
	if err != nil || n == 0 || amount.Amount == 0 {
		return sub, end, err // or a statement we've had, or nothing to bill
	}
	what := fmt.Sprintf("%d %s over the %d included", over, st.GetMeter(), st.GetIncluded())
	return sub, end, owe(ctx, q, sub, what, amount)
}

// meterPrice is what usage of meter costs on plan. A plan with no price for
// it pays nothing.
func meterPrice(ctx context.Context, q *db.Queries, plan, meter string) (MeterPrice, error) {
	which := db.MeterPriceParams{PlanID: plan, Meter: meter, Currency: string(money.USD)}
	row, err := q.MeterPrice(ctx, which)
	if errors.Is(err, pgx.ErrNoRows) {
		return MeterPrice{Per: 1, Amount: money.New(0, money.USD)}, nil
	}
	return MeterPrice{Per: row.Per, Amount: money.New(row.Amount, money.Currency(row.Currency))}, err
}
