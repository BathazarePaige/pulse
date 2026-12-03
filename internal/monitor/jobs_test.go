package monitor

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/egress"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/flags"
	"github.com/dev-marker/pulse/internal/platform/quota"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A job that's delivered twice visits twice, at worst, and is recorded once.
// And a job can only check a monitor of its own tenant.
func TestCheckJob(t *testing.T) {
	var visits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits.Add(1)
	}))
	defer site.Close()
	h := newHandler(t)
	guard := egress.New(netip.MustParseAddrPort(site.Listener.Addr().String()))
	log := slog.New(slog.DiscardHandler)
	checker := NewChecker(h.store, probe.New(guard), flags.New(nil, log), unlimited{}, log)
	acme, globex := as(t, h), as(t, h)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: site.URL})
	m, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}

	due := time.Now().UTC().Truncate(time.Second)
	payload, _ := proto.Marshal(&monitorv1.CheckJob{MonitorId: m.ID.String(), DueAt: timestamppb.New(due)})
	job := events.Event{ID: uuid.NewV7(), Type: events.CheckJob, Payload: payload}
	job.Tenant, _ = tenant.From(acme)
	for range 2 {
		if err := checker.Do(acme, job); err != nil {
			t.Fatal(err)
		}
	}
	checks, err := h.store.Checks(acme, m.ID, uuid.Max(), 10)
	if err != nil || len(checks) != 1 || !checks[0].Up {
		t.Fatalf("got %v, %v, want one result", checks, err)
	}

	// The same job, in an envelope of Globex's: Acme's monitor isn't there to see.
	job.Tenant, _ = tenant.From(globex)
	job.Payload, _ = proto.Marshal(&monitorv1.CheckJob{
		MonitorId: m.ID.String(), DueAt: timestamppb.New(due.Add(time.Minute)),
	})
	before := visits.Load()
	if err := checker.Do(globex, job); err != nil || visits.Load() != before {
		t.Fatalf("got %v, and %d visits, want none", err, visits.Load()-before)
	}
}

// unlimited is a quota that always has room.
type unlimited struct{}

func (unlimited) Take(context.Context, uuid.UUID, string) (quota.Answer, error) {
	return quota.Answer{Known: true, Taken: true}, nil
}

// usedUp is a quota with nothing left: a hard limit of 60, all used.
type usedUp struct{}

func (usedUp) Take(context.Context, uuid.UUID, string) (quota.Answer, error) {
	return quota.Answer{Known: true, Used: 60, Included: 60}, nil
}

// A turn past a hard limit isn't checked. It's in the list as skipped, and
// says why, and it changes nothing else: no visit, no status, no usage.
func TestSkippedTurn(t *testing.T) {
	var visits atomic.Int32
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		visits.Add(1)
	}))
	defer site.Close()
	h := newHandler(t)
	guard := egress.New(netip.MustParseAddrPort(site.Listener.Addr().String()))
	log := slog.New(slog.DiscardHandler)
	checker := NewChecker(h.store, probe.New(guard), flags.New(nil, log), usedUp{}, log)
	acme := as(t, h)
	shop, _ := valid(Settings{Name: "Acme's shop", URL: site.URL})
	m, err := h.store.Create(acme, shop, plenty)
	if err != nil {
		t.Fatal(err)
	}
	due := time.Now().UTC().Truncate(time.Second)
	payload, _ := proto.Marshal(&monitorv1.CheckJob{MonitorId: m.ID.String(), DueAt: timestamppb.New(due)})
	job := events.Event{ID: uuid.NewV7(), Type: events.CheckJob, Payload: payload}
	job.Tenant, _ = tenant.From(acme)
	if err := checker.Do(acme, job); err != nil {
		t.Fatal(err)
	}
	checks, err := h.store.Checks(acme, m.ID, uuid.Max(), 10)
	if err != nil || len(checks) != 1 || !checks[0].Skipped || visits.Load() != 0 {
		t.Fatalf("got %+v, %v, and %d visits, want one skipped turn", checks, err, visits.Load())
	}
	if after, _ := h.store.Monitor(acme, m.ID); after.Status != m.Status {
		t.Fatalf("the status went from %s to %s", m.Status, after.Status)
	}
	var counted int
	const usage = "SELECT count(*) FROM outbox WHERE tenant_id = $1 AND type = $2"
	err = h.store.db.QueryRow(acme, usage, job.Tenant, events.MonitorUsage).Scan(&counted)
	if err != nil || counted != 0 {
		t.Fatalf("%d checks counted, %v, want none", counted, err)
	}
}
