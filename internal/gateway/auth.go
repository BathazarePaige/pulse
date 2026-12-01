package gateway

import (
	"io"
	"net"
	"net/http"
	"time"

	"connectrpc.com/connect"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
)

// cookieName is the session cookie's name. The __Host- prefix is a promise the
// browser enforces: it only accepts the cookie over HTTPS, for this exact host.
func (a *API) cookieName() string {
	if a.secure {
		return "__Host-pulse_session"
	}
	return "pulse_session"
}

// setCookie puts a session token where the browser keeps it, and sends it back
// by itself. maxAge is in seconds, and -1 deletes the cookie.
func (a *API) setCookie(w http.ResponseWriter, token string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     a.cookieName(),
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,                 // no script on the page can read it
		Secure:   a.secure,             // never over plain HTTP
		SameSite: http.SameSiteLaxMode, // not sent along when another site posts to us
	})
}

// account is the public JSON for who's logged in. The token isn't in it. The
// role and its permissions are only there when the session was looked up.
type account struct {
	UserID         string   `json:"user_id"`
	Email          string   `json:"email"`
	Verified       bool     `json:"verified"`
	OrganizationID string   `json:"organization_id"`
	Role           string   `json:"role,omitempty"`
	Permissions    []string `json:"permissions,omitempty"`
}

func publicAccount(s *identityv1.Session) account {
	return account{
		UserID: s.GetUserId(), Email: s.GetEmail(), Verified: s.GetVerified(),
		OrganizationID: s.GetOrganizationId(), Role: s.GetRole(), Permissions: s.GetPermissions(),
	}
}

// started answers a sign-up or a login: the token goes into the cookie, and
// only into the cookie.
func (a *API) started(w http.ResponseWriter, status int, s *identityv1.Session) {
	a.setCookie(w, s.GetToken(), int(time.Until(s.GetExpiresAt().AsTime()).Round(time.Second).Seconds()))
	respond(w, status, publicAccount(s))
}

func (a *API) signUp(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		Organization string `json:"organization"`
		Slug         string `json:"slug"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.auth.SignUp(r.Context(), &identityv1.SignUpRequest{
		Email: in.Email, Password: in.Password,
		OrganizationName: in.Organization, OrganizationSlug: in.Slug,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.started(w, http.StatusCreated, res.GetSession())
}

func (a *API) logIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email        string `json:"email"`
		Password     string `json:"password"`
		Organization string `json:"organization"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	// The address the connection came from. Behind a load balancer, that becomes
	// the address the balancer reports.
	address, _, _ := net.SplitHostPort(r.RemoteAddr)
	res, err := a.auth.LogIn(r.Context(), &identityv1.LogInRequest{
		Email: in.Email, Password: in.Password,
		OrganizationSlug: in.Organization, ClientAddress: address,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.started(w, http.StatusOK, res.GetSession())
}

// logOut ends the session on the server, and then tells the browser to forget the cookie.
func (a *API) logOut(w http.ResponseWriter, r *http.Request) {
	if cookie, err := r.Cookie(a.cookieName()); err == nil {
		req := &identityv1.LogOutRequest{Token: cookie.Value}
		if _, err := a.auth.LogOut(r.Context(), req); err != nil {
			a.fail(w, r, err)
			return
		}
	}
	a.setCookie(w, "", -1)
	w.WriteHeader(http.StatusNoContent)
}

func (a *API) me(w http.ResponseWriter, r *http.Request) {
	respond(w, http.StatusOK, publicAccount(sessionOf(r)))
}

// verifyEmail is where the link in a verification email lands.
func (a *API) verifyEmail(w http.ResponseWriter, r *http.Request) {
	req := &identityv1.VerifyEmailRequest{Token: r.URL.Query().Get("token")}
	if _, err := a.auth.VerifyEmail(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	_, _ = io.WriteString(w, "Your email address is confirmed. You can close this tab.\n")
}

// requestReset answers 202 for every email. Whether a link was sent is between
// identity and that inbox.
func (a *API) requestReset(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Email string `json:"email"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.RequestPasswordResetRequest{Email: in.Email}
	if _, err := a.auth.RequestPasswordReset(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusAccepted, map[string]string{
		"message": "if that address has an account, a reset link is on its way",
	})
}

func (a *API) resetPassword(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string `json:"token"`
		Password string `json:"password"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	req := &identityv1.ResetPasswordRequest{Token: in.Token, NewPassword: in.Password}
	if _, err := a.auth.ResetPassword(r.Context(), req); err != nil {
		a.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
