package analytics

import (
	"cmp"
	"context"
	"errors"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	analyticsv1 "github.com/dev-marker/pulse/gen/pulse/analytics/v1"
	"github.com/dev-marker/pulse/gen/pulse/analytics/v1/analyticsv1connect"
	"github.com/dev-marker/pulse/internal/platform/server"
)

// Staff answers MetricsService: Pulse's own numbers, for the people who run
// it. The contract lets only a staff token in, and the store refuses a
// caller with a tenant, so a mistake in one place isn't enough.
type Staff struct {
	store *Store
	now   func() time.Time
}

// NewStaff returns the metrics API on store.
func NewStaff(store *Store) *Staff {
	return &Staff{store: store, now: time.Now}
}

// MountStaff serves MetricsService on srv. The gateway has no route to it.
func MountStaff(srv *server.Server, staff *Staff, opts connect.HandlerOption) {
	srv.Handle(analyticsv1connect.NewMetricsServiceHandler(staff, opts))
}

// GetMetrics is the bridge of the last months, and the closing MRR worked out
// a second way, from every customer's latest change.
func (h *Staff) GetMetrics(
	ctx context.Context, req *analyticsv1.GetMetricsRequest,
) (*analyticsv1.GetMetricsResponse, error) {
	n := int(cmp.Or(req.GetMonths(), 12))
	if n < 1 || n > 36 {
		return nil, invalid("months must be from 1 to 36")
	}
	now := h.now().UTC()
	this := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	months, err := h.store.Months(ctx, this.AddDate(0, 1-n, 0))
	if errors.Is(err, ErrPlatform) {
		return nil, connect.NewError(connect.CodePermissionDenied, err)
	}
	if err != nil {
		return nil, err
	}
	check, err := h.store.Closing(ctx, this.AddDate(0, 1, 0))
	if err != nil {
		return nil, err
	}
	res := &analyticsv1.GetMetricsResponse{Currency: "USD", ClosingCheck: check}
	for _, m := range months {
		res.Months = append(res.Months, &analyticsv1.Month{
			Month: timestamppb.New(m.Start), Opening: m.Opening, New: m.New, Expansion: m.Expansion,
			Contraction: m.Contraction, Churn: m.Churn, Reactivation: m.Reactivation,
			Standing: m.Standing, Closing: m.Closing, CustomersStart: m.CustomersStart,
			CustomersLost: m.CustomersLost, Customers: m.Customers, TrialsEnded: m.TrialsEnded,
			TrialsConverted: m.TrialsConverted,
		})
	}
	return res, nil
}
