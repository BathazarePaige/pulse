package gateway

import (
	"cmp"
	"net/http"
	"time"
)

// patience is how long a route may take when it isn't the gateway's usual
// time: a check by hand waits for the customer's site, up to its timeout.
var patience = map[string]time.Duration{
	"POST /v1/monitors/{monitor_id}/checks": 25 * time.Second,
}

// Within sets how long a request may take, from the door to its answer.
func (a *API) Within(d time.Duration) *API {
	a.timeout = d
	return a
}

// budget is how long a request may take: one deadline for all of it, set at
// the door. Every call it makes carries what's left, and none adds its own.
func (a *API) budget(r *http.Request) time.Duration {
	_, pattern := a.routes.Handler(r)
	return cmp.Or(patience[pattern], a.timeout)
}
