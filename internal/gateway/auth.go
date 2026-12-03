package gateway

import (
	"io"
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
	State          string   `json:"state,omitempty"`
	Role           string   `json:"role,omitempty"`
	Permissions    []string `json:"permissions,omitempty"`
}

func publicAccount(s *identityv1.Session) account {
	return account{
		UserID: s.GetUserId(), Email: s.GetEmail(), Verified: s.GetVerified(),
		OrganizationID: s.GetOrganizationId(), State: s.GetState(), Role: s.GetRole(),
		Permissions: s.GetPermissions(),
	}
}

// started answers a sign-up or a login: the token goes into the cookie, and
// only into the cookie.
func (a *API) started(w http.ResponseWriter, status int, s *identityv1.Session) {
	a.setCookie(w, s.GetToken(), sessionSeconds(s))
	respond(w, status, publicAccount(s))
}

// sessionSeconds is how long a session's cookie should live.
func sessionSeconds(s *identityv1.Session) int {
	return int(time.Until(s.GetExpiresAt().AsTime()).Round(time.Second).Seconds())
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
	res, err := a.auth.LogIn(r.Context(), &identityv1.LogInRequest{
		Email: in.Email, Password: in.Password,
		OrganizationSlug: in.Organization, ClientAddress: a.client(r).String(),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	// The password was right, and the person is in several organizations. No
	// cookie yet: a 202, their organizations, and the token a choice goes back with.
	if res.GetChoiceToken() != "" {
		choices := []map[string]string{}
		for _, c := range res.GetChoices() {
			choices = append(choices, map[string]string{"name": c.GetName(), "slug": c.GetSlug()})
		}
		respond(w, http.StatusAccepted, map[string]any{
			"choose_organization": choices, "choice_token": res.GetChoiceToken(),
		})
		return
	}
	a.startedOrPending(w, res.GetSession(), res.GetPendingToken())
}

// startedOrPending answers with a session, or, when a second factor is still
// needed, with a 202 and the token that the code goes back with. No cookie yet.
func (a *API) startedOrPending(w http.ResponseWriter, s *identityv1.Session, pending string) {
	if s == nil {
		respond(w, http.StatusAccepted, map[string]string{"second_factor": "totp", "pending_token": pending})
		return
	}
	a.started(w, http.StatusOK, s)
}

// chooseOrganization finishes a login that named no organization.
func (a *API) chooseOrganization(w http.ResponseWriter, r *http.Request) {
	var in struct {
		ChoiceToken  string `json:"choice_token"`
		Organization string `json:"organization"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.auth.ChooseOrganization(r.Context(), &identityv1.ChooseOrganizationRequest{
		ChoiceToken: in.ChoiceToken, OrganizationSlug: in.Organization,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.startedOrPending(w, res.GetSession(), res.GetPendingToken())
}

// finishLogIn is the second step of a login: the pending token, and a code.
func (a *API) finishLogIn(w http.ResponseWriter, r *http.Request) {
	var in struct {
		PendingToken string `json:"pending_token"`
		Code         string `json:"code"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.auth.FinishLogIn(r.Context(), &identityv1.FinishLogInRequest{
		PendingToken: in.PendingToken, Code: in.Code, ClientAddress: a.client(r).String(),
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	a.started(w, http.StatusOK, res.GetSession())
}

// enrollTOTP answers with a secret for the caller's authenticator app.
func (a *API) enrollTOTP(w http.ResponseWriter, r *http.Request) {
	res, err := a.auth.EnrollTOTP(r.Context(), &identityv1.EnrollTOTPRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]string{"secret": res.GetSecret(), "uri": res.GetUri()})
}

// confirmTOTP turns two-factor on, and answers with the recovery codes, once.
func (a *API) confirmTOTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Code string `json:"code"`
	}
	if err := decode(w, r, &in); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.auth.ConfirmTOTP(r.Context(), &identityv1.ConfirmTOTPRequest{Code: in.Code})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	respond(w, http.StatusOK, map[string]any{"recovery_codes": res.GetRecoveryCodes()})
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
