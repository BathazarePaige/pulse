package main

import (
	"context"
	"encoding/binary"
	"fmt"
	"log/slog"
	"math/rand/v2"
	"os"
	"slices"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	billingv1 "github.com/dev-marker/pulse/gen/pulse/billing/v1"
	"github.com/dev-marker/pulse/internal/analytics"
	"github.com/dev-marker/pulse/internal/platform/clickhouse"
	"github.com/dev-marker/pulse/internal/platform/config"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// seed plays a year of a few hundred customers: sign-ups and trials,
// upgrades and downgrades, cancellations and returns, as the events billing
// would have announced, each with its own time. They go to analytics through
// the code its consumer runs, and nowhere else: billing's workflows never
// hear of customers who don't exist. The same year every time it's run.
func seed(ctx context.Context) error {
	cfg, err := config.Load("analytics", "", os.Getenv, config.ClickHouse)
	if err != nil {
		return err
	}
	conn, err := clickhouse.Open(ctx, cfg.ClickHouseURL)
	if err != nil {
		return err
	}
	defer conn.Close()
	now := time.Now().UTC()
	start := time.Date(now.Year(), now.Month()-12, 1, 0, 0, 0, 0, time.UTC)
	y := year{rng: rand.New(rand.NewPCG(29, 29)), now: now}
	for m := range 13 {
		month := start.AddDate(0, m, 0)
		signups := 12 + m*3 - y.rng.IntN(4)
		if m == 7 {
			signups /= 2 // the month of the outage: word got around
		}
		for range signups {
			y.customer(month.Add(time.Duration(y.rng.IntN(28*24)) * time.Hour))
		}
	}
	slices.SortFunc(y.played, func(a, b events.Event) int { return a.Time.Compare(b.Time) })
	store := analytics.NewStore(conn, slog.New(slog.DiscardHandler))
	for page := range slices.Chunk(y.played, 500) {
		if err := store.Changes(ctx, page); err != nil {
			return err
		}
	}
	fmt.Printf("played %d changes of %d customers, from %s to today\n",
		len(y.played), y.customers, start.Format("January 2006"))
	return nil
}

// A year is what happened, as it's played.
type year struct {
	rng       *rand.Rand
	now       time.Time
	played    []events.Event
	customers int
}

// The catalog, in cents a period: starter, pro and business.
var plans = []string{"starter", "pro", "business"}
var monthly = map[string]int64{"starter": 900, "pro": 2900, "business": 9900}

// id is a random ID from the year's own numbers, so a second run plays the
// very same events, and analytics keeps each of them once.
func (y *year) id() (id uuid.UUID) {
	binary.BigEndian.PutUint64(id[:8], y.rng.Uint64())
	binary.BigEndian.PutUint64(id[8:], y.rng.Uint64())
	id[6], id[8] = id[6]&0x0f|0x40, id[8]&0x3f|0x80
	return id
}

// customer plays one customer's life from its sign-up on: a fourteen-day
// trial of Pro, then most of them pay, and some move, leave, or come back.
func (y *year) customer(at time.Time) {
	y.customers++
	org := y.id()
	sub := y.subscribe(org, at, "trialing", "pro", "month")
	at = at.AddDate(0, 0, 14)
	if y.rng.Float64() < 0.3 {
		y.change(org, sub, at, events.SubscriptionCanceled, "canceled", "pro", "month", false)
		return
	}
	plan := plans[y.pick(0.4, 0.45)]
	every := "month"
	if y.rng.Float64() < 0.2 {
		every = "year"
	}
	y.change(org, sub, at, events.SubscriptionChanged, "active", plan, every, false)
	for at.Before(y.now) {
		end := at.AddDate(0, 1, 0)
		if every == "year" {
			end = at.AddDate(1, 0, 0)
		}
		// A bad month: an outage five months ago, and customers left over it.
		leave := 0.03
		if months(end, y.now) == 5 {
			leave = 0.3
		}
		r := y.rng.Float64()
		switch {
		case r < leave:
			y.change(org, sub, at.AddDate(0, 0, 10), events.SubscriptionChanged, "active", plan, every, true)
			y.change(org, sub, end, events.SubscriptionCanceled, "canceled", plan, every, false)
			if y.rng.Float64() < 0.25 {
				back := end.AddDate(0, 1+y.rng.IntN(3), y.rng.IntN(20))
				sub = y.subscribe(org, back, "active", plan, every)
				end = back
			} else {
				return
			}
		case r < leave+0.07 && plan != "business":
			plan = plans[slices.Index(plans, plan)+1]
			y.change(org, sub, at.AddDate(0, 0, 5+y.rng.IntN(20)), events.SubscriptionChanged,
				"active", plan, every, false)
		case r < leave+0.1 && plan != "starter":
			plan = plans[slices.Index(plans, plan)-1]
			y.change(org, sub, end, events.SubscriptionChanged, "active", plan, every, false)
		case r < leave+0.14:
			y.change(org, sub, end, events.SubscriptionChanged, "past_due", plan, every, false)
			back := end.AddDate(0, 0, 4) // it pays in the end
			y.change(org, sub, back, events.SubscriptionChanged, "active", plan, every, false)
		}
		at = end
	}
}

// pick is 0, 1 or 2, with the chances of the first two given.
func (y *year) pick(first, second float64) int {
	switch r := y.rng.Float64(); {
	case r < first:
		return 0
	case r < first+second:
		return 1
	}
	return 2
}

// months is how many whole months a is before b.
func months(a, b time.Time) int {
	return (b.Year()-a.Year())*12 + int(b.Month()) - int(a.Month())
}

// subscribe plays a new subscription, and returns its ID.
func (y *year) subscribe(org uuid.UUID, at time.Time, status, plan, every string) uuid.UUID {
	sub := y.id()
	y.change(org, sub, at, events.SubscriptionCreated, status, plan, every, false)
	return sub
}

// change plays one event, as billing writes it: the subscription as it is
// after the change, with its price. Nothing after today is played.
func (y *year) change(org, sub uuid.UUID, at time.Time, subject, status, plan, every string, leaving bool) {
	if at.After(y.now) {
		return
	}
	amount := monthly[plan]
	if every == "year" {
		amount *= 10
	}
	payload, _ := proto.Marshal(&billingv1.SubscriptionChanged{
		SubscriptionId: sub.String(), PlanId: plan, PriceId: plan + "-" + every + "ly-2026",
		Status: status, CancelAtPeriodEnd: leaving, CurrentPeriodStart: timestamppb.New(at),
		Amount: amount, Currency: "USD", Interval: every,
	})
	y.played = append(y.played, events.Event{
		ID: y.id(), Type: subject, Tenant: org, Time: at, Payload: payload,
	})
}
