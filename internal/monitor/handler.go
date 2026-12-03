package monitor

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/monitor/probe"
	"github.com/dev-marker/pulse/internal/platform/entitled"
	"github.com/dev-marker/pulse/internal/platform/idempotency"
	"github.com/dev-marker/pulse/internal/platform/paging"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves MonitorService, the contract in monitors.proto.
type Handler struct {
	store  *Store
	prober *probe.Prober
	limits Limits
}

// Limits says how far the calling organization may go. entitled.Client is
// one, and a test brings its own.
type Limits interface {
	Limit(ctx context.Context, key string) (entitled.Limit, error)
}

// NewHandler returns a Handler that keeps its monitors in store, visits their
// addresses with prober, and stays inside what limits allows.
func NewHandler(store *Store, prober *probe.Prober, limits Limits) *Handler {
	return &Handler{store: store, prober: prober, limits: limits}
}

// asked is the settings in a request, to create a monitor or to change one.
type asked interface {
	GetName() string
	GetUrl() string
	GetIntervalSeconds() int32
	GetTimeoutSeconds() int32
	GetExpectedStatus() int32
}

// settingsOf reads the settings out of a request, and checks them.
func settingsOf(req asked) (Settings, error) {
	return valid(Settings{
		Name: req.GetName(), URL: req.GetUrl(), ExpectedStatus: int(req.GetExpectedStatus()),
		Interval: time.Duration(req.GetIntervalSeconds()) * time.Second,
		Timeout:  time.Duration(req.GetTimeoutSeconds()) * time.Second,
	})
}

// CreateMonitor checks the settings, and stores a new monitor.
func (h *Handler) CreateMonitor(
	ctx context.Context, req *monitorv1.CreateMonitorRequest,
) (*monitorv1.CreateMonitorResponse, error) {
	set, err := settingsOf(req)
	if err != nil {
		return nil, err
	}
	if err := h.allowed(ctx, &set, req.GetIntervalSeconds() != 0); err != nil {
		return nil, err
	}
	most, err := h.limits.Limit(ctx, entitled.Monitors)
	if err != nil {
		return nil, err
	}
	once := idempotency.For(req.GetIdempotencyKey(), req)
	m, replayed, err := h.store.CreateOnce(ctx, set, most.Value, once)
	switch {
	case errors.Is(err, ErrLimit):
		msg := fmt.Sprintf("the %s plan allows %d monitors", most.Plan, most.Value)
		return nil, entitled.Refuse(entitled.Monitors, msg)
	case errors.Is(err, idempotency.ErrReused):
		return nil, connect.NewError(connect.CodeAlreadyExists, err)
	case err != nil:
		return nil, coded(err)
	}
	return &monitorv1.CreateMonitorResponse{Monitor: toProto(m), Replayed: replayed}, nil
}

// allowed holds settings to what the organization's plan allows. A monitor
// whose interval wasn't chosen gets the plan's shortest, if the default is
// shorter than that.
func (h *Handler) allowed(ctx context.Context, set *Settings, chosen bool) error {
	shortest, err := h.limits.Limit(ctx, entitled.MinInterval)
	if err != nil {
		return err
	}
	least := time.Duration(shortest.Value) * time.Second
	switch {
	case !chosen:
		set.Interval = max(set.Interval, least)
	case set.Interval < least:
		msg := fmt.Sprintf("the %s plan's shortest interval is %ds", shortest.Plan, shortest.Value)
		return entitled.Refuse(entitled.MinInterval, msg)
	}
	return nil
}

// GetMonitor returns one monitor by its ID.
func (h *Handler) GetMonitor(
	ctx context.Context, req *monitorv1.GetMonitorRequest,
) (*monitorv1.GetMonitorResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	m, err := h.store.Monitor(ctx, id)
	if err != nil {
		return nil, coded(err)
	}
	return &monitorv1.GetMonitorResponse{Monitor: toProto(m)}, nil
}

// ListMonitors returns a page of the organization's monitors, oldest first.
func (h *Handler) ListMonitors(
	ctx context.Context, req *monitorv1.ListMonitorsRequest,
) (*monitorv1.ListMonitorsResponse, error) {
	size, err := paging.Size(req.GetPageSize())
	if err != nil {
		return nil, invalid(err.Error())
	}
	// The first page starts after the nil UUID, which every real ID is above.
	last, _, err := paging.Last(req.GetPageToken())
	if err != nil {
		return nil, invalid(err.Error())
	}
	// One more than the page holds says whether there's a page after it.
	monitors, err := h.store.List(ctx, last, size+1)
	if err != nil {
		return nil, coded(err)
	}
	res := &monitorv1.ListMonitorsResponse{}
	if len(monitors) > size {
		monitors = monitors[:size]
		res.NextPageToken = paging.Token(monitors[size-1].ID)
	}
	for _, m := range monitors {
		res.Monitors = append(res.Monitors, toProto(m))
	}
	return res, nil
}

// UpdateMonitor changes the settings a request names, or all of them when it
// names none, checks the result, and stores it.
func (h *Handler) UpdateMonitor(
	ctx context.Context, req *monitorv1.UpdateMonitorRequest,
) (*monitorv1.UpdateMonitorResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	for _, f := range req.GetFields() {
		if !slices.Contains(settable, f) {
			return nil, invalid(fmt.Sprintf("fields: %q isn't a setting", f))
		}
	}
	changes := func(f string) bool {
		return len(req.GetFields()) == 0 || slices.Contains(req.GetFields(), f)
	}
	m, err := h.store.Change(ctx, id, func(set Settings) (Settings, error) {
		if changes("name") {
			set.Name = req.GetName()
		}
		if changes("url") {
			set.URL = req.GetUrl()
		}
		if changes("interval_seconds") {
			set.Interval = time.Duration(req.GetIntervalSeconds()) * time.Second
		}
		if changes("timeout_seconds") {
			set.Timeout = time.Duration(req.GetTimeoutSeconds()) * time.Second
		}
		if changes("expected_status") {
			set.ExpectedStatus = int(req.GetExpectedStatus())
		}
		set, err := valid(set)
		if err != nil || !changes("interval_seconds") {
			return set, err
		}
		return set, h.allowed(ctx, &set, req.GetIntervalSeconds() != 0)
	})
	if err != nil {
		return nil, coded(err)
	}
	return &monitorv1.UpdateMonitorResponse{Monitor: toProto(m)}, nil
}

// settable is every setting an update can name in its fields.
var settable = []string{"name", "url", "interval_seconds", "timeout_seconds", "expected_status"}

// PauseMonitor takes a monitor off the schedule.
func (h *Handler) PauseMonitor(
	ctx context.Context, req *monitorv1.PauseMonitorRequest,
) (*monitorv1.PauseMonitorResponse, error) {
	m, err := h.setPaused(ctx, req.GetId(), true)
	if err != nil {
		return nil, err
	}
	return &monitorv1.PauseMonitorResponse{Monitor: m}, nil
}

// ResumeMonitor puts a paused monitor back on the schedule.
func (h *Handler) ResumeMonitor(
	ctx context.Context, req *monitorv1.ResumeMonitorRequest,
) (*monitorv1.ResumeMonitorResponse, error) {
	m, err := h.setPaused(ctx, req.GetId(), false)
	if err != nil {
		return nil, err
	}
	return &monitorv1.ResumeMonitorResponse{Monitor: m}, nil
}

func (h *Handler) setPaused(ctx context.Context, rawID string, paused bool) (*monitorv1.Monitor, error) {
	id, err := uuid.Parse(rawID)
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	m, err := h.store.SetPaused(ctx, id, paused)
	if err != nil {
		return nil, coded(err)
	}
	return toProto(m), nil
}

// DeleteMonitor removes a monitor, and every check it had.
func (h *Handler) DeleteMonitor(
	ctx context.Context, req *monitorv1.DeleteMonitorRequest,
) (*monitorv1.DeleteMonitorResponse, error) {
	id, err := uuid.Parse(req.GetId())
	if err != nil {
		return nil, invalid("id must be a UUID")
	}
	if err := h.store.Delete(ctx, id); err != nil {
		return nil, coded(err)
	}
	return &monitorv1.DeleteMonitorResponse{}, nil
}

// invalid is an error the caller can fix: it says what's wrong with the request.
func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

// coded gives an error from the store the code a caller can act on.
func coded(err error) error {
	switch {
	case errors.Is(err, ErrNotFound):
		return connect.NewError(connect.CodeNotFound, err)
	case errors.Is(err, tenant.ErrNoTenant):
		return connect.NewError(connect.CodePermissionDenied, errors.New("this call needs a tenant"))
	}
	return err
}

func toProto(m Monitor) *monitorv1.Monitor {
	out := &monitorv1.Monitor{
		Id: m.ID.String(), Name: m.Name, Url: m.URL, ExpectedStatus: int32(m.ExpectedStatus),
		IntervalSeconds: seconds(m.Interval), TimeoutSeconds: seconds(m.Timeout),
		Paused: m.Paused, Status: m.Status, CreatedAt: timestamppb.New(m.CreatedAt),
	}
	if m.CheckedAt != nil {
		out.CheckedAt = timestamppb.New(*m.CheckedAt)
	}
	return out
}
