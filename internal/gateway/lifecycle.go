package gateway

import (
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// organization says where the caller's organization is in its life. A new
// sign-up asks it until the answer is active.
func (a *API) organization(w http.ResponseWriter, r *http.Request) {
	res, err := a.life.GetOrganizationState(r.Context(), &identityv1.GetOrganizationStateRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusOK, res.GetOrganization())
}

// myOrganizations is every organization the caller is in, with their role and its state.
func (a *API) myOrganizations(w http.ResponseWriter, r *http.Request) {
	res, err := a.life.ListMyOrganizations(r.Context(), &identityv1.ListMyOrganizationsRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusOK, res)
}

// closeOrganization closes the caller's organization. The body repeats its
// slug: {"confirm": "acme"}. The answer is a 202, because the closing has
// only started.
func (a *API) closeOrganization(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Confirm string `json:"confirm"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.CloseOrganizationRequest{Confirm: in.Confirm}
	res, err := a.life.CloseOrganization(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusAccepted, res.GetOrganization())
}

// reopenOrganization brings the caller's closed organization back: a 202, the
// way back has only started.
func (a *API) reopenOrganization(w http.ResponseWriter, r *http.Request) {
	res, err := a.life.ReopenOrganization(r.Context(), &identityv1.ReopenOrganizationRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	asJSON(w, http.StatusAccepted, res.GetOrganization())
}

// switchOrganization trades the caller's session for one in another of their
// organizations: {"organization": "globex"}. The new session replaces the old
// cookie, or a 202 asks for a second factor first.
func (a *API) switchOrganization(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Organization string `json:"organization"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	cookie, _ := r.Cookie(a.cookieName()) // identify has seen it
	res, err := a.auth.SwitchOrganization(r.Context(), &identityv1.SwitchOrganizationRequest{
		Token: cookie.Value, OrganizationSlug: in.Organization,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.startedOrPending(w, res.GetSession(), res.GetPendingToken())
}

// asJSON answers with a message as JSON, with the contract's own field names.
func asJSON(w http.ResponseWriter, status int, m proto.Message) {
	body, err := protojson.MarshalOptions{UseProtoNames: true}.Marshal(m)
	if err != nil {
		status, body = http.StatusInternalServerError, []byte(`{}`)
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}
