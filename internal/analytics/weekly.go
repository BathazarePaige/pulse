package analytics

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"time"
	"uuid"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/internal/platform/link"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Links is how analytics makes the link to a week's CSV: where the gateway
// is, the key that signs, and how long a link works.
type Links struct {
	Base string
	Key  []byte
	Life time.Duration
}

// WriteWeek works out an organization's week from the daily rollups, writes
// it to the file store as a CSV, a line per monitor and day, and signs a
// link to it. Run again, it writes the same file under the same name.
func (s *Steps) WriteWeek(
	ctx context.Context, org uuid.UUID, from time.Time, names map[string]string,
) (tenancy.Week, error) {
	ctx = tenant.With(ctx, org)
	to := from.AddDate(0, 0, 7)
	week := tenancy.Week{Org: org, From: from, To: to}
	all, err := s.store.Report(ctx, Range{From: from, To: to, Bucket: analyticsv1.Bucket_BUCKET_DAY})
	if err != nil {
		return week, err
	}
	incidents, err := s.store.Incidents(ctx, from, to)
	if err != nil {
		return week, err
	}
	var out bytes.Buffer
	w := csv.NewWriter(&out)
	w.Write([]string{"day", "monitor", "checks", "up", "uptime", "p50_ms", "p95_ms", "p99_ms"})
	for _, m := range all.GetMonitors() {
		name := cmp.Or(names[m.GetMonitorId()], m.GetMonitorId())
		st := m.GetStats()
		week.Monitors = append(week.Monitors, tenancy.MonitorWeek{
			Name: name, Checks: st.GetChecks(), Uptime: st.GetUptime(), P95: st.GetP95Ms(),
			Incidents: incidents[m.GetMonitorId()],
		})
		week.Incidents += incidents[m.GetMonitorId()]
		id, _ := uuid.Parse(m.GetMonitorId())
		days, err := s.store.Report(ctx, Range{Monitor: id, From: from, To: to,
			Bucket: analyticsv1.Bucket_BUCKET_DAY})
		if err != nil {
			return week, err
		}
		for _, p := range days.GetPoints() {
			d := p.GetStats()
			w.Write([]string{p.GetAt().AsTime().Format(time.DateOnly), name,
				strconv.FormatInt(d.GetChecks(), 10), strconv.FormatInt(d.GetUp(), 10),
				fmt.Sprintf("%.3f", d.GetUptime()), fmt.Sprintf("%.1f", d.GetP50Ms()),
				fmt.Sprintf("%.1f", d.GetP95Ms()), fmt.Sprintf("%.1f", d.GetP99Ms())})
		}
	}
	w.Flush()
	slices.SortFunc(week.Monitors, func(a, b tenancy.MonitorWeek) int { return cmp.Compare(b.P95, a.P95) })
	if len(week.Monitors) > 0 {
		week.Slowest = week.Monitors[0].Name
	}
	id := tenancy.ReportID(org, from)
	name := "reports/" + org.String() + "/" + id.String() + ".csv"
	if _, err := s.files.Write(ctx, name, &out); err != nil {
		return week, err
	}
	week.Expires = time.Now().Add(s.links.Life).Truncate(time.Second)
	q := url.Values{}
	q.Set("expires", strconv.FormatInt(week.Expires.Unix(), 10))
	q.Set("signature", link.Sign(s.links.Key, id, week.Expires))
	week.Link = s.links.Base + "/v1/reports/" + id.String() + "/download?" + q.Encode()
	return week, errors.Join(w.Error())
}

// Incidents counts, for each monitor of the tenant in ctx, the times it went
// down between from and to: a failed check after one that was up.
func (s *Store) Incidents(ctx context.Context, from, to time.Time) (map[string]int, error) {
	rows, err := s.query(ctx, `SELECT toString(monitor_id), countIf(NOT up AND was_up) FROM (
		SELECT monitor_id, up, lagInFrame(up, 1, true) OVER (PARTITION BY monitor_id
			ORDER BY started_at ROWS BETWEEN 1 PRECEDING AND CURRENT ROW) AS was_up
		FROM check_results WHERE started_at >= ? AND started_at < ?)
		GROUP BY monitor_id`, from, to)
	if err != nil {
		return nil, err
	}
	found := map[string]int{}
	for rows.Next() {
		var id string
		var n uint64
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		found[id] = int(n)
	}
	return found, errors.Join(rows.Err(), rows.Close())
}

// CountWeek is Pulse's own numbers as they stand at the moment at: this
// month's so far, and the month before's.
func (s *Steps) CountWeek(ctx context.Context, at time.Time) (tenancy.Numbers, error) {
	this := time.Date(at.Year(), at.Month(), 1, 0, 0, 0, 0, time.UTC)
	months, err := s.store.Months(ctx, this.AddDate(0, -1, 0))
	n := tenancy.Numbers{Month: this, Last: this.AddDate(0, -1, 0)}
	if err != nil || len(months) == 0 {
		return n, err
	}
	m := months[len(months)-1]
	if len(months) > 1 {
		n.LastMRR = months[0].Closing
	}
	n.MRR, n.New, n.Churn = m.Closing, m.New+m.Expansion+m.Reactivation, m.Churn+m.Contraction
	n.Customers, n.Lost = m.Customers, m.CustomersLost
	n.TrialsEnded, n.Converted = m.TrialsEnded, m.TrialsConverted
	return n, nil
}
