package gateway

import (
	"net/http"
	"time"

	entitlementsv1 "github.com/dev-marker/pulse/gen/pulse/entitlements/v1"
)

// entitlements is the public JSON for what an organization may do.
type entitlements struct {
	Plan      string               `json:"plan"`
	Limits    map[string]int64     `json:"limits"`
	Features  map[string]bool      `json:"features"`
	Overrides map[string]time.Time `json:"overrides"`
}

func (a *API) getEntitlements(w http.ResponseWriter, r *http.Request) {
	res, err := a.plans.GetEntitlements(r.Context(), &entitlementsv1.GetEntitlementsRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	set := res.GetEntitlements()
	out := entitlements{
		Plan: set.GetPlan(), Limits: set.GetLimits(), Features: set.GetFeatures(),
		Overrides: map[string]time.Time{},
	}
	for key, until := range set.GetOverrides() {
		out.Overrides[key] = until.AsTime()
	}
	respond(w, http.StatusOK, out)
}
