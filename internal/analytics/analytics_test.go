package analytics

import (
	"context"
	"log/slog"
	"math"
	"math/rand/v2"
	"slices"
	"testing"
	"time"
	"uuid"

	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/analytics/migrations"
	"github.com/dev-marker/pulse/internal/platform/clickhouse/chtest"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

func newStore(t *testing.T) *Store {
	return NewStore(chtest.Open(t, "analytics", migrations.FS), slog.New(slog.DiscardHandler))
}

// day is a day long gone, at midnight: the tests' checks are in it.
var day = time.Now().UTC().Truncate(24*time.Hour).AddDate(0, 0, -3)

// checked is n checks of one monitor, a minute apart from day on, with the
// latency and the up that latency and up say for each.
func checked(
	org, monitor uuid.UUID, n int, latency func(i int) int32, up func(i int) bool,
) []*monitorv1.CheckResult {
	checks := make([]*monitorv1.CheckResult, n)
	for i := range checks {
		checks[i] = &monitorv1.CheckResult{
			Id: uuid.NewV7().String(), TenantId: org.String(), MonitorId: monitor.String(),
			StartedAt: timestamppb.New(day.Add(time.Duration(i) * time.Minute)), Up: up(i),
			StatusCode: 200, TotalUs: latency(i),
		}
	}
	return checks
}

// batch is the event a shipment would send with checks in it.
func batch(t *testing.T, checks []*monitorv1.CheckResult) events.Event {
	t.Helper()
	payload, err := proto.Marshal(&monitorv1.CheckBatch{Shipment: "test", Checks: checks})
	if err != nil {
		t.Fatal(err)
	}
	return events.Event{ID: uuid.NewV7(), Type: events.ChecksRecorded, Time: time.Now(), Payload: payload}
}

// record stores checks as one batch.
func record(t *testing.T, s *Store, checks []*monitorv1.CheckResult) {
	t.Helper()
	if err := s.Record(t.Context(), []events.Event{batch(t, checks)}); err != nil {
		t.Fatal(err)
	}
}

// counted is how many checks org has in each table: the raw rows, and the
// sums in each rollup.
func counted(t *testing.T, s *Store, org uuid.UUID) [3]uint64 {
	t.Helper()
	var n [3]uint64
	for i, sql := range []string{"SELECT count() FROM check_results",
		"SELECT sum(checks) FROM checks_hourly", "SELECT sum(checks) FROM checks_daily"} {
		rows, err := s.query(tenant.With(t.Context(), org), sql)
		if err != nil {
			t.Fatal(err)
		}
		for rows.Next() {
			if err := rows.Scan(&n[i]); err != nil {
				t.Fatal(err)
			}
		}
		rows.Close()
	}
	return n
}

func always(int) bool  { return true }
func steady(int) int32 { return 50_000 }

// A batch delivered twice is stored once: in the table, and in every rollup.
func TestBatchIsStoredOnce(t *testing.T) {
	s := newStore(t)
	org := uuid.NewV7()
	b := batch(t, checked(org, uuid.NewV7(), 500, steady, always))
	for range 2 {
		if err := s.Record(t.Context(), []events.Event{b}); err != nil {
			t.Fatal(err)
		}
	}
	if got := counted(t, s, org); got != [3]uint64{500, 500, 500} {
		t.Fatalf("checks, hourly, daily: %v, want 500 each", got)
	}
	// Another batch is another batch, even with the same checks in it.
	record(t, s, checked(org, uuid.NewV7(), 10, steady, always))
	if got := counted(t, s, org); got != [3]uint64{510, 510, 510} {
		t.Fatalf("checks, hourly, daily: %v, want 510 each", got)
	}
}

// An organization reads its own checks, and nothing of anybody else's, and
// ClickHouse refuses a query that doesn't say whose it is.
func TestNobodyReadsAnotherOrganization(t *testing.T) {
	s := newStore(t)
	acme, globex := uuid.NewV7(), uuid.NewV7()
	shop := uuid.NewV7()
	err := s.Record(t.Context(), []events.Event{
		batch(t, checked(acme, shop, 100, steady, always)),
		batch(t, checked(globex, uuid.NewV7(), 30, steady, always)),
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := counted(t, s, globex); got != [3]uint64{30, 30, 30} {
		t.Errorf("Globex counts %v, want only its own 30", got)
	}
	// Globex asks for Acme's shop by its ID, and gets what an unknown ID gets.
	r := Range{Monitor: shop, From: day, To: day.Add(24 * time.Hour), Bucket: analyticsv1.Bucket_BUCKET_DAY}
	report, err := s.Report(tenant.With(t.Context(), globex), r)
	if err != nil {
		t.Fatal(err)
	}
	if report.GetTotal().GetChecks() != 0 || len(report.GetPoints()) != 0 || len(report.GetMonitors()) != 0 {
		t.Errorf("Globex read Acme's shop: %v", report)
	}
	if _, err := s.query(t.Context(), "SELECT count() FROM check_results"); err == nil {
		t.Error("a query without an organization ran")
	}
	if _, err := s.conn.Query(t.Context(), "SELECT count() FROM check_results"); err == nil {
		t.Error("ClickHouse ran a query that doesn't say whose rows it wants")
	}
}

// The rollups add up to what the checks say, counted by hand, and a p95
// read from merged hourly states is the day's p95, within 1%. The average of
// each hour's p95 isn't, and that's why we keep states.
func TestRollupsAgreeWithEveryCheck(t *testing.T) {
	s := newStore(t)
	org, shop := uuid.NewV7(), uuid.NewV7()
	random := rand.New(rand.NewPCG(1, 2))
	// A day of checks, a minute apart: 1,440 of them. Every hundredth is
	// down. Two hours are slow, about two seconds, and the rest about 50 ms.
	latencies := make([]int32, 1440)
	for i := range latencies {
		ms := 50 * math.Exp(0.3*random.NormFloat64())
		if hour := i / 60; hour == 14 || hour == 15 {
			ms *= 40
		}
		latencies[i] = int32(ms * 1000)
	}
	up := func(i int) bool { return i%100 != 0 }
	checks := checked(org, shop, 1440, func(i int) int32 { return latencies[i] }, up)
	if err := s.Record(t.Context(), []events.Event{batch(t, checks)}); err != nil {
		t.Fatal(err)
	}

	r := Range{Monitor: shop, From: day, To: day.Add(24 * time.Hour), Bucket: analyticsv1.Bucket_BUCKET_HOUR}
	report, err := s.Report(tenant.With(t.Context(), org), r)
	if err != nil {
		t.Fatal(err)
	}
	total := report.GetTotal()
	if total.GetChecks() != 1440 || total.GetUp() != 1440-15 || total.GetUptime() != 98.958 {
		t.Errorf("total %v, want 1440 checks, 1425 up, 98.958%%", total)
	}
	if n := len(report.GetPoints()); n != 24 {
		t.Errorf("%d points, want one an hour", n)
	}
	if first := report.GetPoints()[0].GetStats(); first.GetChecks() != 60 || first.GetUp() != 59 {
		t.Errorf("the first hour: %v, want 60 checks, 59 up", first)
	}

	var ups []float64
	var hourly []float64
	for hour := range 24 {
		var these []float64
		for i := hour * 60; i < hour*60+60; i++ {
			if up(i) {
				these = append(these, float64(latencies[i])/1000)
			}
		}
		hourly = append(hourly, exact(these, 0.95))
		ups = append(ups, these...)
	}
	truth := exact(ups, 0.95)
	if got := total.GetP95Ms(); math.Abs(got-truth)/truth > 0.01 {
		t.Errorf("p95 from merged states %.1f ms, the exact one %.1f ms: more than 1%% apart", got, truth)
	}
	average := 0.0
	for _, p := range hourly {
		average += p / 24
	}
	t.Logf("p95 of the day %.1f ms; from states %.1f ms; the average of hourly p95s %.1f ms",
		truth, total.GetP95Ms(), average)
	if math.Abs(average-truth)/truth < 0.5 {
		t.Errorf("the average of hourly p95s, %.1f ms, came out near the truth: "+
			"the test lost its point", average)
	}
}

// exact is the p-th percentile of values, the way ClickHouse's
// quantileExact picks it: the value at position p times the count.
func exact(values []float64, p float64) float64 {
	sorted := slices.Sorted(slices.Values(values))
	return sorted[int(p*float64(len(sorted)-1))]
}

// plan is a Limits that answers as a plan with history days of history.
type plan struct {
	name    string
	history int64
}

func (p plan) Limit(context.Context, string) (entitled.Limit, error) {
	return entitled.Limit{Value: p.history, Plan: p.name}, nil
}
