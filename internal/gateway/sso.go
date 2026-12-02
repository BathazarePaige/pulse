package gateway

import (
	"crypto/subtle"
	"errors"
	"html/template"
	"net/http"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// connection is the public JSON for an organization's single sign-on. There's
// no secret in it: that goes in, and never comes out.
type connection struct {
	Issuer      string `json:"issuer"`
	ClientID    string `json:"client_id"`
	DefaultRole string `json:"default_role"`
	Enforced    bool   `json:"enforced"`
}

func publicConnection(c *identityv1.Connection) connection {
	return connection{
		Issuer: c.GetIssuer(), ClientID: c.GetClientId(),
		DefaultRole: c.GetDefaultRole(), Enforced: c.GetEnforced(),
	}
}

func (a *API) getSSO(w http.ResponseWriter, r *http.Request) {
	res, err := a.sso.GetConnection(r.Context(), &identityv1.GetConnectionRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicConnection(res.GetConnection()))
}

func (a *API) setSSO(w http.ResponseWriter, r *http.Request) {
	var in struct {
		connection
		ClientSecret string `json:"client_secret"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.sso.SetConnection(r.Context(), &identityv1.SetConnectionRequest{
		Connection: &identityv1.Connection{
			Issuer: in.Issuer, ClientId: in.ClientID, DefaultRole: in.DefaultRole, Enforced: in.Enforced,
		},
		ClientSecret: in.ClientSecret,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, publicConnection(res.GetConnection()))
}

func (a *API) removeSSO(w http.ResponseWriter, r *http.Request) {
	if _, err := a.sso.RemoveConnection(r.Context(), &identityv1.RemoveConnectionRequest{}); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// stateCookie ties a login at an identity provider to the browser that started
// it. It only travels to our two single sign-on routes.
func (a *API) stateCookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name: "pulse_sso", Value: value, Path: "/v1/sso/", MaxAge: maxAge,
		HttpOnly: true, Secure: a.secure, SameSite: http.SameSiteLaxMode,
	}
}

// startSSO sends a browser to the identity provider of the organization in the
// address, with the state it has to bring back.
func (a *API) startSSO(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.StartSSORequest{OrganizationSlug: r.PathValue("slug")}
	res, err := a.auth.StartSSO(r.Context(), req)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	http.SetCookie(w, a.stateCookie(res.GetState(), 600))
	http.Redirect(w, r, res.GetRedirectUrl(), http.StatusFound)
}

// finishSSO is where the provider sends the browser back. The state in the
// address must be the one in this browser's cookie. Then identity does the rest.
func (a *API) finishSSO(w http.ResponseWriter, r *http.Request) {
	state, code := r.URL.Query().Get("state"), r.URL.Query().Get("code")
	cookie, err := r.Cookie("pulse_sso")
	if err != nil || state == "" || subtle.ConstantTimeCompare([]byte(cookie.Value), []byte(state)) != 1 {
		err := errors.New("this login wasn't started in this browser")
		a.fail(w, r, connect.NewError(connect.CodePermissionDenied, err))
		return
	}
	http.SetCookie(w, a.stateCookie("", -1))
	res, err := a.auth.FinishSSO(r.Context(), &identityv1.FinishSSORequest{State: state, Code: code})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	s := res.GetSession()
	a.setCookie(w, s.GetToken(), sessionSeconds(s))
	// The address with the code in it shouldn't stay in the address bar, or in
	// the history. So the browser moves on.
	http.Redirect(w, r, "/v1/sso/done", http.StatusSeeOther)
}

// Two pages, until Pulse has a frontend: the one where a login through an
// identity provider begins, and the one where it ends.
var (
	loginPage = template.Must(template.New("login").Parse(`<!doctype html>
<meta charset="utf-8">
<title>Pulse</title>
<body style="font: 20px/1.6 system-ui, sans-serif; margin: 12vh auto; max-width: 34em">
<h1>Log in to Pulse</h1>
<p>The organization <b>{{.}}</b> logs in through its own identity provider.</p>
<p><a href="/v1/sso/{{.}}/start">Continue with single sign-on</a></p>
`))
	signedInPage = template.Must(template.New("done").Parse(`<!doctype html>
<meta charset="utf-8">
<title>Pulse</title>
<body style="font: 20px/1.6 system-ui, sans-serif; margin: 12vh auto; max-width: 34em">
<h1>You're signed in to Pulse</h1>
<p>You came in through your organization's identity provider, as <b>{{.GetEmail}}</b>.</p>
<p>Your role here is <b>{{.GetRole}}</b>.</p>
`))
)

func (a *API) loginSSO(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = loginPage.Execute(w, r.PathValue("slug"))
}

func (a *API) signedIn(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_ = signedInPage.Execute(w, sessionOf(r))
}
