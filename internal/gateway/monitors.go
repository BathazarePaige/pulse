package gateway

import (
	"net/http"
	"time"

	"connectrpc.com/connect"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
)

// monitor is the public JSON for a monitor.
type monitor struct {
	ID              string     `json:"id"`
	Name            string     `json:"name"`
	URL             string     `json:"url"`
	IntervalSeconds int32      `json:"interval_seconds"`
	TimeoutSeconds  int32      `json:"timeout_seconds"`
	ExpectedStatus  int32      `json:"expected_status"`
	Paused          bool       `json:"paused"`
	Status          string     `json:"status"`
	CheckedAt       *time.Time `json:"checked_at"`
	CreatedAt       time.Time  `json:"created_at"`
}

func publicMonitor(m *monitorv1.Monitor) monitor {
	out := monitor{
		ID: m.GetId(), Name: m.GetName(), URL: m.GetUrl(), IntervalSeconds: m.GetIntervalSeconds(),
		TimeoutSeconds: m.GetTimeoutSeconds(), ExpectedStatus: m.GetExpectedStatus(),
		Paused: m.GetPaused(), Status: m.GetStatus(), CreatedAt: m.GetCreatedAt().AsTime(),
	}
	if m.GetCheckedAt() != nil {
		at := m.GetCheckedAt().AsTime()
		out.CheckedAt = &at
	}
	return out
}

// monitorSettings is the JSON body of a new monitor, and of a changed one.
type monitorSettings struct {
	Name            string `json:"name"`
	URL             string `json:"url"`
	IntervalSeconds int32  `json:"interval_seconds"`
	TimeoutSeconds  int32  `json:"timeout_seconds"`
	ExpectedStatus  int32  `json:"expected_status"`
}

func (a *API) listMonitors(w http.ResponseWriter, r *http.Request) {
	res, err := a.monitors.ListMonitors(r.Context(), &monitorv1.ListMonitorsRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	monitors := make([]monitor, 0, len(res.GetMonitors()))
	for _, m := range res.GetMonitors() {
		monitors = append(monitors, publicMonitor(m))
	}
	respond(w, http.StatusOK, map[string]any{"monitors": monitors})
}

func (a *API) createMonitor(w http.ResponseWriter, r *http.Request) {
	var in monitorSettings
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.monitors.CreateMonitor(r.Context(), &monitorv1.CreateMonitorRequest{
		Name: in.Name, Url: in.URL, IntervalSeconds: in.IntervalSeconds,
		TimeoutSeconds: in.TimeoutSeconds, ExpectedStatus: in.ExpectedStatus,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusCreated, publicMonitor(res.GetMonitor()))
}

func (a *API) getMonitor(w http.ResponseWriter, r *http.Request) {
	req := &monitorv1.GetMonitorRequest{Id: r.PathValue("id")}
	res, err := a.monitors.GetMonitor(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicMonitor(res.GetMonitor()))
}

func (a *API) updateMonitor(w http.ResponseWriter, r *http.Request) {
	var in monitorSettings
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.monitors.UpdateMonitor(r.Context(), &monitorv1.UpdateMonitorRequest{
		Id: r.PathValue("id"), Name: in.Name, Url: in.URL, IntervalSeconds: in.IntervalSeconds,
		TimeoutSeconds: in.TimeoutSeconds, ExpectedStatus: in.ExpectedStatus,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicMonitor(res.GetMonitor()))
}

func (a *API) deleteMonitor(w http.ResponseWriter, r *http.Request) {
	req := &monitorv1.DeleteMonitorRequest{Id: r.PathValue("id")}
	if _, err := a.monitors.DeleteMonitor(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) pauseMonitor(w http.ResponseWriter, r *http.Request) {
	req := &monitorv1.PauseMonitorRequest{Id: r.PathValue("id")}
	res, err := a.monitors.PauseMonitor(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicMonitor(res.GetMonitor()))
}

func (a *API) resumeMonitor(w http.ResponseWriter, r *http.Request) {
	req := &monitorv1.ResumeMonitorRequest{Id: r.PathValue("id")}
	res, err := a.monitors.ResumeMonitor(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicMonitor(res.GetMonitor()))
}
