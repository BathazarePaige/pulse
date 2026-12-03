package gateway

import (
	"context"
	"uuid"

	"github.com/dev-marker/pulse/api"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
)

// The public API's monitors: the contract's operations, on the monitor service.
// The compiler holds us to the contract: every operation in it is a method here.
var _ api.StrictServerInterface = (*API)(nil)

// publicMonitor is a monitor the way the contract says it.
func publicMonitor(m *monitorv1.Monitor) api.Monitor {
	id, _ := uuid.Parse(m.GetId())
	out := api.Monitor{
		Id: id, Name: m.GetName(), Url: m.GetUrl(), IntervalSeconds: int(m.GetIntervalSeconds()),
		TimeoutSeconds: int(m.GetTimeoutSeconds()), ExpectedStatus: int(m.GetExpectedStatus()),
		Paused: m.GetPaused(), Status: api.MonitorStatus(m.GetStatus()),
		CreatedAt: m.GetCreatedAt().AsTime(),
	}
	if m.GetCheckedAt() != nil {
		at := m.GetCheckedAt().AsTime()
		out.CheckedAt = &at
	}
	return out
}

func (a *API) ListMonitors(
	ctx context.Context, req api.ListMonitorsRequestObject,
) (api.ListMonitorsResponseObject, error) {
	res, err := a.monitors.ListMonitors(ctx, &monitorv1.ListMonitorsRequest{
		PageSize: int32(value(req.Params.Limit)), PageToken: value(req.Params.Cursor),
	})
	if err != nil {
		return nil, err
	}
	page := api.MonitorPage{Monitors: []api.Monitor{}, NextCursor: some(res.GetNextPageToken())}
	for _, m := range res.GetMonitors() {
		page.Monitors = append(page.Monitors, publicMonitor(m))
	}
	return api.ListMonitors200JSONResponse{Body: page}, nil
}

func (a *API) CreateMonitor(
	ctx context.Context, req api.CreateMonitorRequestObject,
) (api.CreateMonitorResponseObject, error) {
	in := req.Body
	res, err := a.monitors.CreateMonitor(ctx, &monitorv1.CreateMonitorRequest{
		Name: in.Name, Url: in.Url, IntervalSeconds: int32(value(in.IntervalSeconds)),
		TimeoutSeconds: int32(value(in.TimeoutSeconds)), ExpectedStatus: int32(value(in.ExpectedStatus)),
		IdempotencyKey: value(req.Params.IdempotencyKey),
	})
	if err != nil {
		return nil, err
	}
	out := api.CreateMonitor201JSONResponse{Body: publicMonitor(res.GetMonitor())}
	out.Headers.IdempotentReplayed = some(res.GetReplayed())
	return out, nil
}

func (a *API) GetMonitor(
	ctx context.Context, req api.GetMonitorRequestObject,
) (api.GetMonitorResponseObject, error) {
	res, err := a.monitors.GetMonitor(ctx, &monitorv1.GetMonitorRequest{Id: req.MonitorId.String()})
	if err != nil {
		return nil, err
	}
	return api.GetMonitor200JSONResponse{Body: publicMonitor(res.GetMonitor())}, nil
}

// UpdateMonitor changes the settings the body has, and no others. Each one it
// has is named in fields, so the service leaves the rest as they are.
func (a *API) UpdateMonitor(
	ctx context.Context, req api.UpdateMonitorRequestObject,
) (api.UpdateMonitorResponseObject, error) {
	in, change := req.Body, &monitorv1.UpdateMonitorRequest{Id: req.MonitorId.String()}
	if in.Name != nil {
		change.Name = *in.Name
		change.Fields = append(change.Fields, "name")
	}
	if in.Url != nil {
		change.Url = *in.Url
		change.Fields = append(change.Fields, "url")
	}
	if in.IntervalSeconds != nil {
		change.IntervalSeconds = int32(*in.IntervalSeconds)
		change.Fields = append(change.Fields, "interval_seconds")
	}
	if in.TimeoutSeconds != nil {
		change.TimeoutSeconds = int32(*in.TimeoutSeconds)
		change.Fields = append(change.Fields, "timeout_seconds")
	}
	if in.ExpectedStatus != nil {
		change.ExpectedStatus = int32(*in.ExpectedStatus)
		change.Fields = append(change.Fields, "expected_status")
	}
	res, err := a.monitors.UpdateMonitor(ctx, change)
	if err != nil {
		return nil, err
	}
	return api.UpdateMonitor200JSONResponse{Body: publicMonitor(res.GetMonitor())}, nil
}

// ReplaceMonitor is the PUT our own pages used before there was a contract.
// It stays for as long as v1 does, or until its sunset, whichever comes first.
func (a *API) ReplaceMonitor(
	ctx context.Context, req api.ReplaceMonitorRequestObject,
) (api.ReplaceMonitorResponseObject, error) {
	in := req.Body
	res, err := a.monitors.UpdateMonitor(ctx, &monitorv1.UpdateMonitorRequest{
		Id: req.MonitorId.String(), Name: in.Name, Url: in.Url,
		IntervalSeconds: int32(value(in.IntervalSeconds)), TimeoutSeconds: int32(value(in.TimeoutSeconds)),
		ExpectedStatus: int32(value(in.ExpectedStatus)),
	})
	if err != nil {
		return nil, err
	}
	return api.ReplaceMonitor200JSONResponse{Body: publicMonitor(res.GetMonitor())}, nil
}

func (a *API) DeleteMonitor(
	ctx context.Context, req api.DeleteMonitorRequestObject,
) (api.DeleteMonitorResponseObject, error) {
	_, err := a.monitors.DeleteMonitor(ctx, &monitorv1.DeleteMonitorRequest{Id: req.MonitorId.String()})
	if err != nil {
		return nil, err
	}
	return api.DeleteMonitor204Response{}, nil
}

func (a *API) PauseMonitor(
	ctx context.Context, req api.PauseMonitorRequestObject,
) (api.PauseMonitorResponseObject, error) {
	res, err := a.monitors.PauseMonitor(ctx, &monitorv1.PauseMonitorRequest{Id: req.MonitorId.String()})
	if err != nil {
		return nil, err
	}
	return api.PauseMonitor200JSONResponse{Body: publicMonitor(res.GetMonitor())}, nil
}

func (a *API) ResumeMonitor(
	ctx context.Context, req api.ResumeMonitorRequestObject,
) (api.ResumeMonitorResponseObject, error) {
	res, err := a.monitors.ResumeMonitor(ctx, &monitorv1.ResumeMonitorRequest{Id: req.MonitorId.String()})
	if err != nil {
		return nil, err
	}
	return api.ResumeMonitor200JSONResponse{Body: publicMonitor(res.GetMonitor())}, nil
}

// some is a pointer to v, or nil when v is its zero value: a field the JSON leaves out.
func some[T comparable](v T) *T {
	var zero T
	if v == zero {
		return nil
	}
	return &v
}

// value is what p points at, or the zero value when p is nil.
func value[T any](p *T) T {
	if p == nil {
		var zero T
		return zero
	}
	return *p
}
