package gateway

import (
	"cmp"
	"context"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"slices"
	"strconv"
	"time"
	"uuid"

	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/dev-marker/pulse/api"
	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/internal/platform/authz"
)

// Reports: two operations in the contract, for people and for keys with
// monitors:read. Analytics does the adding up, and says how far back a plan
// may look.

// GetMonitorReport is one monitor's report on a range.
func (a *API) GetMonitorReport(
	ctx context.Context, req api.GetMonitorReportRequestObject,
) (api.GetMonitorReportResponseObject, error) {
	p := req.Params
	r, err := a.report(ctx, req.MonitorId.String(), p.From, p.To, (*string)(p.Bucket))
	if err != nil {
		return nil, err
	}
	return api.GetMonitorReport200JSONResponse{Body: r}, nil
}

// GetReport is the whole organization's report on a range.
func (a *API) GetReport(
	ctx context.Context, req api.GetReportRequestObject,
) (api.GetReportResponseObject, error) {
	p := req.Params
	r, err := a.report(ctx, "", p.From, p.To, (*string)(p.Bucket))
	if err != nil {
		return nil, err
	}
	return api.GetReport200JSONResponse{Body: r}, nil
}

// lastWeek is the range of a report that doesn't say.
const lastWeek = 7 * 24 * time.Hour

// buckets is how the contract names analytics' buckets.
var buckets = map[string]analyticsv1.Bucket{
	"hour": analyticsv1.Bucket_BUCKET_HOUR, "day": analyticsv1.Bucket_BUCKET_DAY,
}

// report asks analytics for a report on one monitor, or every monitor.
func (a *API) report(
	ctx context.Context, monitor string, from, to *time.Time, bucket *string,
) (api.Report, error) {
	until := time.Now().UTC()
	if to != nil {
		until = *to
	}
	since := until.Add(-lastWeek)
	if from != nil {
		since = *from
	}
	res, err := a.reports.GetReport(ctx, &analyticsv1.GetReportRequest{
		MonitorId: monitor, From: timestamppb.New(since), To: timestamppb.New(until),
		Bucket: buckets[cmp.Or(value(bucket), "day")],
	})
	if err != nil {
		return api.Report{}, err
	}
	r := api.Report{
		From: res.GetFrom().AsTime(), To: res.GetTo().AsTime(),
		Bucket: api.ReportBucket(cmp.Or(value(bucket), "day")), Total: publicStats(res.GetTotal()),
		Points: []api.Point{}, Monitors: []api.MonitorStats{},
	}
	for _, p := range res.GetPoints() {
		r.Points = append(r.Points, api.Point{At: p.GetAt().AsTime(), Stats: publicStats(p.GetStats())})
	}
	for _, m := range res.GetMonitors() {
		id, _ := uuid.Parse(m.GetMonitorId())
		r.Monitors = append(r.Monitors, api.MonitorStats{MonitorId: id, Stats: publicStats(m.GetStats())})
	}
	return r, nil
}

func publicStats(s *analyticsv1.Stats) api.Stats {
	return api.Stats{
		Checks: s.GetChecks(), Up: s.GetUp(), Uptime: s.GetUptime(),
		P50Ms: s.GetP50Ms(), P95Ms: s.GetP95Ms(), P99Ms: s.GetP99Ms(),
	}
}

// weekCSV streams one week of the session's own organization, as a CSV: the
// link says which week, and until when, and the session says whose. A link
// sent to Acme opens nothing for anybody signed in to another organization.
func (a *API) weekCSV(w http.ResponseWriter, r *http.Request) {
	s := sessionOf(r)
	if !slices.Contains(s.GetPermissions(), authz.MonitorsRead) {
		answer(w, r, forbidden, "this needs "+authz.MonitorsRead, nil)
		return
	}
	name := "reports/" + s.GetOrganizationId() + "/" + r.PathValue("id") + ".csv"
	f, size, err := a.files.Open(r.Context(), name)
	if errors.Is(err, fs.ErrNotExist) {
		answer(w, r, notFound, "no such report", nil)
		return
	}
	if err != nil {
		a.fail(w, r, err)
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "text/csv; charset=utf-8")
	h.Set("Content-Length", strconv.FormatInt(size, 10))
	h.Set("Content-Disposition", `attachment; filename="week.csv"`)
	if _, err := io.Copy(w, f); err != nil {
		a.log.WarnContext(r.Context(), "report: cut short", "report", r.PathValue("id"), "err", err)
	}
}
