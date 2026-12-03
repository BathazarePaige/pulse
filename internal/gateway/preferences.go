package gateway

import (
	"net/http"

	"connectrpc.com/connect"

	notifyv1 "github.com/dev-marker/pulse/gen/pulse/notify/v1"
)

// preference is the public JSON for what a person hears about, and how.
type preference struct {
	Topic    string `json:"topic"`
	Channel  string `json:"channel"`
	Enabled  bool   `json:"enabled"`
	Required bool   `json:"required,omitempty"`
}

// getPreferences answers GET /v1/preferences.
func (a *API) getPreferences(w http.ResponseWriter, r *http.Request) {
	res, err := a.notifications.GetPreferences(r.Context(), &notifyv1.GetPreferencesRequest{})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	prefs := []preference{}
	for _, p := range res.GetPreferences() {
		prefs = append(prefs, preference{p.GetTopic(), p.GetChannel(), p.GetEnabled(), p.GetRequired()})
	}
	respond(w, http.StatusOK, prefs)
}

// setPreference answers PUT /v1/preferences: {"topic", "channel", "enabled"}.
func (a *API) setPreference(w http.ResponseWriter, r *http.Request) {
	var body preference
	if err := decode(w, r, &body); err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return
	}
	res, err := a.notifications.SetPreference(r.Context(), &notifyv1.SetPreferenceRequest{
		Topic: body.Topic, Channel: body.Channel, Enabled: body.Enabled,
	})
	if err != nil {
		a.fail(w, r, err)
		return
	}
	p := res.GetPreference()
	respond(w, http.StatusOK, preference{p.GetTopic(), p.GetChannel(), p.GetEnabled(), p.GetRequired()})
}
