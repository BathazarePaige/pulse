package gateway

import (
	"net/http"
	"time"

	"google.golang.org/protobuf/types/known/durationpb"

	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
	"github.com/dev-marker/pulse/internal/platform/rpc"
)

// check is the public JSON for one visit. Its durations are in milliseconds.
type check struct {
	ID            string    `json:"id"`
	StartedAt     time.Time `json:"started_at"`
	Up            bool      `json:"up"`
	StatusCode    int32     `json:"status_code"`
	Error         string    `json:"error,omitempty"`
	Skipped       bool      `json:"skipped,omitempty"`
	RemoteAddress string    `json:"remote_address,omitempty"`
	Timings       timings   `json:"timings_ms"`
}

type timings struct {
	DNS       float64 `json:"dns"`
	Connect   float64 `json:"connect"`
	TLS       float64 `json:"tls"`
	FirstByte float64 `json:"first_byte"`
	Total     float64 `json:"total"`
}

func publicCheck(c *monitorv1.Check) check {
	// Milliseconds, with the microseconds behind the point.
	ms := func(d *durationpb.Duration) float64 { return float64(d.AsDuration().Microseconds()) / 1000 }
	return check{
		ID: c.GetId(), StartedAt: c.GetStartedAt().AsTime(), Up: c.GetUp(), StatusCode: c.GetStatusCode(),
		Error: c.GetError(), Skipped: c.GetSkipped(), RemoteAddress: c.GetRemoteAddress(),
		Timings: timings{
			DNS: ms(c.GetDns()), Connect: ms(c.GetConnect()), TLS: ms(c.GetTls()),
			FirstByte: ms(c.GetFirstByte()), Total: ms(c.GetTotal()),
		},
	}
}

// checkPatience is what a check by hand may take: the longest timeout a
// monitor can have, and a little more. Every other call gets the kit's two seconds.
const checkPatience = 25 * time.Second

// runCheck visits a monitor's address now, and answers with what it found.
func (a *API) runCheck(w http.ResponseWriter, r *http.Request) {
	ctx := rpc.WithTimeout(r.Context(), checkPatience)
	req := &monitorv1.RunCheckRequest{MonitorId: r.PathValue("id")}
	res, err := a.monitors.RunCheck(ctx, req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusCreated, publicCheck(res.GetCheck()))
}

func (a *API) listChecks(w http.ResponseWriter, r *http.Request) {
	req := &monitorv1.ListChecksRequest{MonitorId: r.PathValue("id")}
	res, err := a.monitors.ListChecks(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	checks := make([]check, 0, len(res.GetChecks()))
	for _, c := range res.GetChecks() {
		checks = append(checks, publicCheck(c))
	}
	respond(w, http.StatusOK, map[string]any{"checks": checks})
}
