package monitor

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// grants is a plan in a test: a value for each key.
type grants map[string]int64

func (g grants) Limit(_ context.Context, key string) (entitled.Limit, error) {
	n, ok := g[key]
	if !ok {
		return entitled.Limit{}, entitled.ErrUnknown
	}
	return entitled.Limit{Value: n, Plan: "starter"}, nil
}

// plenty is more monitors than any other test makes, and generous is a plan
// that allows that many.
const plenty = 100

var generous = grants{entitled.Monitors: plenty, entitled.MinInterval: 30}

// shop is the address in every monitor these tests make.
const shop = "https://shop.acme.test"

// Twenty creates at once, for an organization whose plan allows five
// monitors. Five get in, and the plan refuses the other fifteen.
func TestMonitorLimitHolds(t *testing.T) {
	h := newHandler(t)
	h.limits = grants{entitled.Monitors: 5, entitled.MinInterval: 30}
	acme := as(t, h)
	var made, refused atomic.Int32
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Go(func() {
			name := fmt.Sprint("Shop ", i)
			_, err := h.CreateMonitor(acme, &monitorv1.CreateMonitorRequest{Name: name, Url: shop})
			if _, ok := entitled.Refused(err); ok {
				refused.Add(1)
			} else if err == nil {
				made.Add(1)
			}
		})
	}
	wg.Wait()
	if made.Load() != 5 || refused.Load() != 15 {
		t.Fatalf("made %d and refused %d, and the plan allows 5", made.Load(), refused.Load())
	}
}

// An interval shorter than the plan's shortest is refused, and says what the
// shortest is. A monitor that doesn't choose gets the shortest.
func TestShortestInterval(t *testing.T) {
	h := newHandler(t)
	h.limits = grants{entitled.Monitors: 5, entitled.MinInterval: 300}
	acme := as(t, h)
	fast := &monitorv1.CreateMonitorRequest{Name: "Shop", Url: shop, IntervalSeconds: 60}
	_, err := h.CreateMonitor(acme, fast)
	if key, ok := entitled.Refused(err); !ok || key != entitled.MinInterval {
		t.Fatalf("every minute on a five minute plan: got %v, want a refusal for the plan", err)
	}
	res, err := h.CreateMonitor(acme, &monitorv1.CreateMonitorRequest{Name: "Shop", Url: shop})
	if err != nil || res.GetMonitor().GetIntervalSeconds() != 300 {
		t.Fatalf("got %v, %v, want a monitor checked every 300 seconds", res.GetMonitor(), err)
	}
}

// A tenant's share of the workers follows its plan, from the entitlements
// service's news. Each word counts once, and an old one that arrives late
// changes nothing.
func TestInFlightFollowsThePlan(t *testing.T) {
	h := newHandler(t)
	globex := overdue(t, h, as(t, h), 30, time.Minute)
	consumer := events.NewConsumer(nil, h.store.db, "monitor-allowances", events.EntitlementsChanged,
		h.store.Allowance, slog.New(slog.DiscardHandler))
	news := func(n int64, at time.Time) events.Event {
		set := &entitlementsv1.Entitlements{Limits: map[string]int64{entitled.ChecksInFlight: n}}
		payload, err := proto.Marshal(set)
		if err != nil {
			t.Fatal(err)
		}
		return events.Event{ID: uuid.NewV7(), Type: events.EntitlementsChanged, Tenant: globex, Time: at,
			Payload: payload}
	}
	starter := news(4, time.Now())
	for _, e := range []events.Event{starter, starter, news(24, time.Now().Add(-time.Minute))} {
		if _, err := consumer.Handle(t.Context(), e); err != nil {
			t.Fatal(err)
		}
	}
	s := NewScheduler(h.store.db, queueOf(0), slog.New(slog.DiscardHandler))
	if _, err := s.Claim(t.Context(), 50); err != nil {
		t.Fatal(err)
	}
	if got := busy(t, h, globex); got != 4 {
		t.Fatalf("%d turns in flight, want the 4 that Starter allows", got)
	}
}
