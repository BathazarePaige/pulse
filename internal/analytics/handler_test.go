package analytics

import (
	"testing"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// A report covers the range it's asked for, in its buckets, as far back as
// the plan allows, and no further.
func TestReportRangesAndWindow(t *testing.T) {
	s := newStore(t)
	org, shop := uuid.NewV7(), uuid.NewV7()
	record(t, s, checked(org, shop, 3*1440, steady, always))
	now := day.Add(36 * time.Hour)
	h := &Handler{store: s, limits: plan{"starter", 30}, now: func() time.Time { return now }}
	ctx := tenant.With(t.Context(), org)
	ask := func(from, to time.Time, b analyticsv1.Bucket) (*analyticsv1.GetReportResponse, error) {
		return h.GetReport(ctx, &analyticsv1.GetReportRequest{
			MonitorId: shop.String(), From: timestamppb.New(from), To: timestamppb.New(to), Bucket: b,
		})
	}
	for _, c := range []struct {
		name     string
		from, to time.Time
		bucket   analyticsv1.Bucket
		points   int
		checks   int64
	}{
		{"three days, a point a day", day, day.Add(72 * time.Hour),
			analyticsv1.Bucket_BUCKET_DAY, 3, 3 * 1440},
		{"a day, a point an hour", day, day.Add(24 * time.Hour), analyticsv1.Bucket_BUCKET_HOUR, 24, 1440},
		{"from the middle of a day starts at its midnight", day.Add(13 * time.Hour), day.Add(24 * time.Hour),
			analyticsv1.Bucket_BUCKET_DAY, 1, 1440},
		{"the plan's first day", now.AddDate(0, 0, -30).Truncate(24 * time.Hour), now,
			analyticsv1.Bucket_BUCKET_DAY, 2, 2 * 1440}, // to is in the second day, which counts whole
	} {
		r, err := ask(c.from, c.to, c.bucket)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if len(r.GetPoints()) != c.points || r.GetTotal().GetChecks() != c.checks {
			t.Errorf("%s: %d points and %d checks, want %d and %d", c.name, len(r.GetPoints()),
				r.GetTotal().GetChecks(), c.points, c.checks)
		}
	}

	for _, c := range []struct {
		name     string
		from, to time.Time
		bucket   analyticsv1.Bucket
		code     connect.Code
	}{
		{"no bucket", day, now, analyticsv1.Bucket_BUCKET_UNSPECIFIED, connect.CodeInvalidArgument},
		{"backwards", now, day, analyticsv1.Bucket_BUCKET_DAY, connect.CodeInvalidArgument},
		{"too many hours", now.Add(-1001 * time.Hour), now,
			analyticsv1.Bucket_BUCKET_HOUR, connect.CodeInvalidArgument},
		{"a day past the plan", now.AddDate(0, 0, -31), now,
			analyticsv1.Bucket_BUCKET_DAY, connect.CodeFailedPrecondition},
	} {
		_, err := ask(c.from, c.to, c.bucket)
		if connect.CodeOf(err) != c.code {
			t.Errorf("%s: %v, want %v", c.name, err, c.code)
		}
	}
	_, err := ask(now.AddDate(0, 0, -90), now, analyticsv1.Bucket_BUCKET_DAY)
	if key, ok := entitled.Refused(err); !ok || key != entitled.HistoryDays {
		t.Errorf("ninety days on starter: %v, want refused for %s", err, entitled.HistoryDays)
	}
	// An override that opens a year opens ninety days.
	h.limits = plan{"starter", 365}
	if _, err := ask(now.AddDate(0, 0, -90), now, analyticsv1.Bucket_BUCKET_DAY); err != nil {
		t.Errorf("ninety days with a year's override: %v", err)
	}
}
