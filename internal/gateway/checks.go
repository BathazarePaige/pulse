package gateway

import (
	"context"
	"uuid"

	"google.golang.org/protobuf/types/known/durationpb"

	"github.com/dev-marker/pulse/api"
	monitorv1 "github.com/dev-marker/pulse/gen/pulse/monitor/v1"
)

// publicCheck is a check the way the contract says it. Its durations are in
// milliseconds, with the microseconds behind the point.
func publicCheck(c *monitorv1.Check) api.Check {
	ms := func(d *durationpb.Duration) float64 { return float64(d.AsDuration().Microseconds()) / 1000 }
	id, _ := uuid.Parse(c.GetId())
	return api.Check{
		Id: id, StartedAt: c.GetStartedAt().AsTime(), Up: c.GetUp(), StatusCode: int(c.GetStatusCode()),
		Error: some(c.GetError()), Skipped: some(c.GetSkipped()), RemoteAddress: some(c.GetRemoteAddress()),
		TimingsMs: api.Timings{
			Dns: ms(c.GetDns()), Connect: ms(c.GetConnect()), Tls: ms(c.GetTls()),
			FirstByte: ms(c.GetFirstByte()), Total: ms(c.GetTotal()),
		},
	}
}

func (a *API) ListChecks(
	ctx context.Context, req api.ListChecksRequestObject,
) (api.ListChecksResponseObject, error) {
	res, err := a.monitors.ListChecks(ctx, &monitorv1.ListChecksRequest{
		MonitorId: req.MonitorId.String(), PageSize: int32(value(req.Params.Limit)),
		PageToken: value(req.Params.Cursor),
	})
	if err != nil {
		return nil, err
	}
	page := api.CheckPage{Checks: []api.Check{}, NextCursor: some(res.GetNextPageToken())}
	for _, c := range res.GetChecks() {
		page.Checks = append(page.Checks, publicCheck(c))
	}
	return api.ListChecks200JSONResponse{Body: page}, nil
}

// RunCheck visits a monitor's address now, and answers with what it found.
func (a *API) RunCheck(
	ctx context.Context, req api.RunCheckRequestObject,
) (api.RunCheckResponseObject, error) {
	res, err := a.monitors.RunCheck(ctx, &monitorv1.RunCheckRequest{MonitorId: req.MonitorId.String()})
	if err != nil {
		return nil, err
	}
	return api.RunCheck201JSONResponse{Body: publicCheck(res.GetCheck())}, nil
}
