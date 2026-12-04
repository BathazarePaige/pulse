package analytics

import (
	"context"
	"errors"
	"fmt"
	"time"
	"uuid"

	"connectrpc.com/connect"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/gen/pulse/analytics/v1/analyticsv1connect"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Limits is what the handler asks of entitlements: entitled.Client.
type Limits interface {
	Limit(ctx context.Context, key string) (entitled.Limit, error)
}

// Handler serves AnalyticsService, the contract in analytics.proto.
type Handler struct {
	store  *Store
	limits Limits
	now    func() time.Time
}

// NewHandler returns a Handler that reads through store, as far back as
// limits says the organization's plan may look.
func NewHandler(store *Store, limits Limits) *Handler {
	return &Handler{store: store, limits: limits, now: time.Now}
}

// Mount serves analytics' contract on srv, behind opts.
func Mount(srv *server.Server, analytics *Handler, opts connect.HandlerOption) {
	srv.Handle(analyticsv1connect.NewAnalyticsServiceHandler(analytics, opts))
}

// widest is how many buckets one report may have.
const widest = 1000

// GetReport returns the calling organization's report on a range.
func (h *Handler) GetReport(
	ctx context.Context, req *analyticsv1.GetReportRequest,
) (*analyticsv1.GetReportResponse, error) {
	r, err := h.ranged(req)
	if err != nil {
		return nil, err
	}
	if err := h.allowed(ctx, r.From); err != nil {
		return nil, err
	}
	report, err := h.store.Report(ctx, r)
	if errors.Is(err, tenant.ErrNoTenant) {
		return nil, connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	}
	return report, err
}

// ranged reads the range a request asks for, from the start of its first
// bucket, and refuses one that isn't a range.
func (h *Handler) ranged(req *analyticsv1.GetReportRequest) (Range, error) {
	r := Range{Bucket: req.GetBucket()}
	size := map[analyticsv1.Bucket]time.Duration{
		analyticsv1.Bucket_BUCKET_HOUR: time.Hour, analyticsv1.Bucket_BUCKET_DAY: 24 * time.Hour,
	}[r.Bucket]
	if req.GetMonitorId() != "" {
		id, err := uuid.Parse(req.GetMonitorId())
		if err != nil {
			return r, invalid("monitor_id isn't an ID")
		}
		r.Monitor = id
	}
	r.From, r.To = req.GetFrom().AsTime().Truncate(size), req.GetTo().AsTime()
	switch {
	case size == 0:
		return r, invalid("bucket must be hour or day")
	case req.GetFrom() == nil || req.GetTo() == nil || !r.From.Before(r.To):
		return r, invalid("from must come before to")
	case r.To.Sub(r.From) > widest*size:
		return r, invalid(fmt.Sprintf("a report has at most %d buckets", widest))
	}
	return r, nil
}

// allowed says whether the organization's plan looks back as far as from:
// to the start of the day that many days ago.
func (h *Handler) allowed(ctx context.Context, from time.Time) error {
	history, err := h.limits.Limit(ctx, entitled.HistoryDays)
	if err != nil {
		return err
	}
	earliest := h.now().AddDate(0, 0, -int(history.Value)).Truncate(24 * time.Hour)
	if from.Before(earliest) {
		msg := fmt.Sprintf("%s shows %d days, from %s",
			history.Plan, history.Value, earliest.Format(time.DateOnly))
		return entitled.Refuse(entitled.HistoryDays, msg)
	}
	return nil
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}
