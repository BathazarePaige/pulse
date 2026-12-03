package metering

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
	"github.com/dev-marker/pulse/internal/metering/db"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/quota"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// A Lag says how many usage events wait for the meter. events.Batcher is one.
type Lag interface {
	Waiting(ctx context.Context) (int, error)
}

// Quotas keeps our copy of every organization's billing periods and what
// they include, keeps the counters in Redis honest, tells customers when
// they're close, and sends billing a statement when a period is over.
type Quotas struct {
	db         *pgxpool.Pool
	q          *db.Queries
	usage      *Store
	rdb        *redis.Client
	lag        Lag
	every      time.Duration // how often the chore runs
	closeAfter time.Duration // how long a period waits for late usage
	log        *slog.Logger
}

// NewQuotas returns Quotas that remember in pool, count with usage, and keep
// the counters in rdb.
func NewQuotas(
	pool *pgxpool.Pool, usage *Store, rdb *redis.Client, lag Lag, every, closeAfter time.Duration,
	log *slog.Logger,
) *Quotas {
	return &Quotas{
		db: pool, q: db.New(pool), usage: usage, rdb: rdb, lag: lag, every: every,
		closeAfter: closeAfter, log: log,
	}
}

// Period is the handler for billing's subscription events: the period the
// subscription is in now, which is when its quota resets.
func (k *Quotas) Period(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var sub billingv1.SubscriptionChanged
	if err := e.Decode(&sub); err != nil {
		return err
	}
	return k.q.WithTx(tx).SavePeriod(ctx, db.SavePeriodParams{
		TenantID: e.Tenant, StartAt: sub.GetCurrentPeriodStart().AsTime(),
		EndAt: sub.GetCurrentPeriodEnd().AsTime(), ChangedAt: e.Time,
	})
}

// Allowance is the handler for entitlements' events: what the plan includes
// now, and whether it stops there. It's the allowance of the period it was
// given in.
func (k *Quotas) Allowance(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var set entitlementsv1.Entitlements
	if err := e.Decode(&set); err != nil {
		return err
	}
	included, ok := set.GetLimits()[entitled.ChecksPerPeriod]
	if !ok {
		return fmt.Errorf("%w: %s isn't in the set", entitled.ErrUnknown, entitled.ChecksPerPeriod)
	}
	q := k.q.WithTx(tx)
	n, err := q.SaveAllowance(ctx, db.SaveAllowanceParams{
		TenantID: e.Tenant, PlanID: set.GetPlan(), ChecksIncluded: included,
		ChecksOverage: set.GetFeatures()[entitled.ChecksOverage], ChangedAt: e.Time,
	})
	if err != nil || n == 0 {
		return err // or older news than what we know
	}
	return q.AllowPeriod(ctx, db.AllowPeriodParams{TenantID: e.Tenant, At: e.Time})
}

// Run does the quota chore whenever it's due and this copy claims it, until
// ctx is done.
func (k *Quotas) Run(ctx context.Context) error {
	for {
		n, err := k.q.ClaimChore(ctx, db.ClaimChoreParams{Name: "quotas", EverySeconds: k.every.Seconds()})
		switch {
		case err != nil && ctx.Err() == nil:
			k.log.WarnContext(ctx, "quotas: can't claim the chore", "err", err)
		case n == 1:
			if err := k.Round(ctx); err != nil {
				k.log.WarnContext(ctx, "quotas: round stopped early", "err", err)
			}
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(k.every):
		}
	}
}

// Round does the quota chore once, for every period we know. While the meter
// is behind, it leaves everything as it is.
func (k *Quotas) Round(ctx context.Context) error {
	if waiting, err := k.lag.Waiting(ctx); err != nil || waiting > batchBehind {
		k.log.WarnContext(ctx, "quotas: the meter is behind, round skipped", "waiting", waiting, "err", err)
		return nil
	}
	open, err := k.q.OpenPeriods(ctx)
	if err != nil {
		return err
	}
	for _, p := range open {
		used, err := k.Reconcile(ctx, p)
		if err != nil {
			return err
		}
		if err := k.alert(ctx, p, used); err != nil {
			return err
		}
	}
	ended, err := k.q.EndedPeriods(ctx, k.closeAfter.Seconds())
	if err != nil {
		return err
	}
	for _, p := range ended {
		if err := k.close(ctx, p); err != nil {
			return err
		}
	}
	return nil
}

// batchBehind is how many waiting events count as a meter that's behind.
const batchBehind = 1000

// settle is how far behind now we trust the meter's count. What was taken
// after that comes from Redis, which remembers takes by the second.
const settle = 10 * time.Second

//go:embed reconcile.lua
var reconcileLua string

var reconcile = redis.NewScript(reconcileLua)

// Reconcile sets the counter of a period going on now from ClickHouse: every
// check the meter has counted up to settle ago, plus what was taken since.
// A counter Redis lost comes back, and one that drifted is corrected.
func (k *Quotas) Reconcile(ctx context.Context, p db.Period) (int64, error) {
	since := time.Now().Add(-settle).Truncate(time.Second)
	counted, err := k.usage.Counted(ctx, p.TenantID, usage.Checks, p.StartAt, since)
	if err != nil {
		return 0, err
	}
	hard := 1
	if *p.ChecksOverage {
		hard = 0
	}
	key := []string{quota.Key(usage.Checks, p.TenantID)}
	res, err := reconcile.Run(ctx, k.rdb, key, p.StartAt.Unix(), p.EndAt.Unix(), *p.ChecksIncluded, hard,
		counted, since.Unix(), p.EndAt.Add(k.closeAfter).Unix()).Int64Slice()
	if err != nil {
		return 0, err
	}
	switch was, used := res[0], res[1]; {
	case was < 0:
		k.log.InfoContext(ctx, "quotas: counter rebuilt", "org", p.TenantID, "used", used)
	case was != used:
		k.log.InfoContext(ctx, "quotas: counter corrected", "org", p.TenantID, "was", was, "used", used)
	}
	return res[1], nil
}

// alert tells an organization once a period that it has used 80 percent of
// what's included, and once that it has used all of it.
func (k *Quotas) alert(ctx context.Context, p db.Period, used int64) error {
	included := *p.ChecksIncluded
	for _, percent := range []int32{100, 80} {
		if included <= 0 || used*100 < int64(percent)*included {
			continue
		}
		return pgx.BeginFunc(ctx, k.db, func(tx pgx.Tx) error {
			q := k.q.WithTx(tx)
			told := db.AlertParams{TenantID: p.TenantID, StartAt: p.StartAt, Alerted: percent}
			n, err := q.Alert(ctx, told)
			if err != nil || n == 0 {
				return err // or they've heard it already
			}
			return events.AddFor(ctx, tx, p.TenantID, events.QuotaReached, &meteringv1.QuotaReached{
				Meter: usage.Checks, Percent: percent, Used: used, Included: included,
				Hard: !*p.ChecksOverage, PeriodEnd: timestamppb.New(p.EndAt),
			})
		})
	}
	return nil
}

// Quota is where org stands against its period for meter, as the gate sees it.
func (k *Quotas) Quota(ctx context.Context, org uuid.UUID, meter string) (quota.State, bool, error) {
	return quota.New(k.rdb).Read(ctx, org, meter)
}

// close counts a period that ended closeAfter ago, in ClickHouse, and sends
// its statement to billing, once. Usage that arrives later than that isn't
// billed: the lag is ours, and so is its cost.
func (k *Quotas) close(ctx context.Context, p db.Period) error {
	used, err := k.usage.Counted(ctx, p.TenantID, usage.Checks, p.StartAt, p.EndAt)
	if err != nil {
		return err
	}
	return pgx.BeginFunc(ctx, k.db, func(tx pgx.Tx) error {
		which := db.ClosePeriodParams{TenantID: p.TenantID, StartAt: p.StartAt}
		n, err := k.q.WithTx(tx).ClosePeriod(ctx, which)
		if err != nil || n == 0 {
			return err // closed already
		}
		k.log.InfoContext(ctx, "quotas: period closed", "org", p.TenantID, "used", used)
		return events.AddFor(ctx, tx, p.TenantID, events.PeriodClosed, &meteringv1.Statement{
			Meter: usage.Checks, PlanId: *p.PlanID, Used: used, Included: *p.ChecksIncluded,
			PeriodStart: timestamppb.New(p.StartAt), PeriodEnd: timestamppb.New(p.EndAt),
		})
	})
}
