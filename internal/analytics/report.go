package analytics

import (
	"context"
	"math"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
)

// A Range is what a report covers: from and to, cut into buckets, and for
// one monitor or, with the nil ID, for all of them.
type Range struct {
	Monitor  uuid.UUID
	From, To time.Time
	Bucket   analyticsv1.Bucket
}

// rollups is where each bucket's states are kept, and what dates a row there.
var rollups = map[analyticsv1.Bucket]struct{ table, at string }{
	analyticsv1.Bucket_BUCKET_HOUR: {"checks_hourly", "hour"},
	analyticsv1.Bucket_BUCKET_DAY:  {"checks_daily", "toDateTime(day)"},
}

// Report adds a range up from its rollup, in one read: per bucket, per
// monitor, and in all. Each sum merges the states of the rows it covers, so
// a percentile of a week is the percentile of every check in that week.
func (s *Store) Report(ctx context.Context, r Range) (*analyticsv1.GetReportResponse, error) {
	rollup := rollups[r.Bucket]
	rows, err := s.query(ctx, `SELECT `+rollup.at+` AS at, toString(monitor_id) AS monitor,
		sum(checks), sum(up_checks), quantilesDDMerge(0.01, 0.5, 0.95, 0.99)(latency)
		FROM `+rollup.table+`
		WHERE at >= ? AND at < ? AND (monitor_id = ? OR ?)
		GROUP BY GROUPING SETS ((at), (monitor), ())
		ORDER BY at, monitor`, r.From, r.To, r.Monitor.String(), r.Monitor == uuid.Nil())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	report := &analyticsv1.GetReportResponse{
		From: timestamppb.New(r.From), To: timestamppb.New(r.To), Bucket: r.Bucket,
		Total: &analyticsv1.Stats{},
	}
	for rows.Next() {
		var at time.Time
		var monitor string
		var checks, up uint64
		var latency []float64
		if err := rows.Scan(&at, &monitor, &checks, &up, &latency); err != nil {
			return nil, err
		}
		stats := statsOf(checks, up, latency)
		switch {
		case monitor != "":
			line := &analyticsv1.MonitorStats{MonitorId: monitor, Stats: stats}
			report.Monitors = append(report.Monitors, line)
		case at.Unix() != 0:
			report.Points = append(report.Points, &analyticsv1.Point{At: timestamppb.New(at), Stats: stats})
		default:
			report.Total = stats
		}
	}
	return report, rows.Err()
}

// statsOf turns sums and merged percentiles into what a customer reads.
func statsOf(checks, up uint64, latency []float64) *analyticsv1.Stats {
	s := &analyticsv1.Stats{Checks: int64(checks), Up: int64(up)}
	if checks > 0 {
		s.Uptime = math.Round(1e5*float64(up)/float64(checks)) / 1e3
	}
	if up > 0 && len(latency) == 3 {
		s.P50Ms, s.P95Ms, s.P99Ms = ms(latency[0]), ms(latency[1]), ms(latency[2])
	}
	return s
}

// ms is a time in microseconds, in milliseconds, to a tenth.
func ms(us float64) float64 {
	return math.Round(us/100) / 10
}
