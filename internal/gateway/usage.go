package gateway

import (
	"cmp"
	"errors"
	"net/http"
	"time"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/types/known/timestamppb"

	meteringv1 "github.com/dev-marker/pulse/gen/pulse/metering/v1"
)

// meter is the public JSON for one meter's usage: the total over the range,
// and a point for every hour, day or month that has any.
type meter struct {
	Meter  string  `json:"meter"`
	Total  int64   `json:"total"`
	Points []point `json:"points"`
}

type point struct {
	Start    time.Time `json:"start"`
	Quantity int64     `json:"quantity"`
}

// grains is every grain a caller may ask for, by name.
var grains = map[string]meteringv1.Grain{
	"hour":  meteringv1.Grain_GRAIN_HOUR,
	"day":   meteringv1.Grain_GRAIN_DAY,
	"month": meteringv1.Grain_GRAIN_MONTH,
}

// getUsage answers GET /v1/usage?from=&to=&grain=, with times in RFC 3339.
// Without them, it's this month so far, by day.
func (a *API) getUsage(w http.ResponseWriter, r *http.Request) {
	now := time.Now().UTC()
	from, to := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC), now
	var err error
	if v := r.URL.Query().Get("from"); v != "" {
		from, err = time.Parse(time.RFC3339, v)
	}
	if v := r.URL.Query().Get("to"); v != "" && err == nil {
		to, err = time.Parse(time.RFC3339, v)
	}
	grain, ok := grains[cmp.Or(r.URL.Query().Get("grain"), "day")]
	if err != nil || !ok {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, errors.New("bad from, to or grain")))
		return
	}
	req := &meteringv1.GetUsageRequest{From: timestamppb.New(from), To: timestamppb.New(to), Grain: grain}
	res, err := a.usage.GetUsage(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	meters := []meter{}
	for _, m := range res.GetMeters() {
		out := meter{Meter: m.GetMeter(), Total: m.GetTotal()}
		for _, p := range m.GetPoints() {
			out.Points = append(out.Points, point{Start: p.GetStart().AsTime(), Quantity: p.GetQuantity()})
		}
		meters = append(meters, out)
	}
	respond(w, http.StatusOK, meters)
}
