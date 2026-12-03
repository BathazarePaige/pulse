package gateway

import (
	"io"
	"net/http"

	"connectrpc.com/connect"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
)

// The routes of outbound webhooks: where an organization wants to be told,
// and what it was sent. Inbound webhooks, from the payment provider, are
// /v1/webhooks/… and have nothing to do with these. The JSON is the
// contract's own, field for field, until the public API gets its own.

func (a *API) listEndpoints(w http.ResponseWriter, r *http.Request) {
	res, err := a.webhooks.ListEndpoints(r.Context(), &webhooksv1.ListEndpointsRequest{})
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) createEndpoint(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.CreateEndpointRequest{}
	if a.read(w, r, in) {
		res, err := a.webhooks.CreateEndpoint(r.Context(), in)
		a.reply(w, r, http.StatusCreated, res, err)
	}
}

func (a *API) getEndpoint(w http.ResponseWriter, r *http.Request) {
	res, err := a.webhooks.GetEndpoint(r.Context(), &webhooksv1.GetEndpointRequest{Id: r.PathValue("id")})
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) updateEndpoint(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.UpdateEndpointRequest{}
	if a.read(w, r, in) {
		in.Id = r.PathValue("id")
		res, err := a.webhooks.UpdateEndpoint(r.Context(), in)
		a.reply(w, r, http.StatusOK, res, err)
	}
}

func (a *API) deleteEndpoint(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.DeleteEndpointRequest{Id: r.PathValue("id")}
	_, err := a.webhooks.DeleteEndpoint(r.Context(), in)
	a.reply(w, r, http.StatusNoContent, nil, err)
}

func (a *API) enableEndpoint(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.EnableEndpointRequest{Id: r.PathValue("id")}
	res, err := a.webhooks.EnableEndpoint(r.Context(), in)
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) getSecret(w http.ResponseWriter, r *http.Request) {
	res, err := a.webhooks.GetSecret(r.Context(), &webhooksv1.GetSecretRequest{Id: r.PathValue("id")})
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) rotateSecret(w http.ResponseWriter, r *http.Request) {
	res, err := a.webhooks.RotateSecret(r.Context(), &webhooksv1.RotateSecretRequest{Id: r.PathValue("id")})
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) sendTest(w http.ResponseWriter, r *http.Request) {
	res, err := a.webhooks.SendTest(r.Context(), &webhooksv1.SendTestRequest{Id: r.PathValue("id")})
	a.reply(w, r, http.StatusAccepted, res, err)
}

func (a *API) listMessages(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.ListMessagesRequest{EndpointId: r.PathValue("id")}
	res, err := a.webhooks.ListMessages(r.Context(), in)
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) listAttempts(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.ListAttemptsRequest{EndpointId: r.PathValue("id"), MessageId: r.PathValue("message")}
	res, err := a.webhooks.ListAttempts(r.Context(), in)
	a.reply(w, r, http.StatusOK, res, err)
}

func (a *API) resend(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.ResendRequest{EndpointId: r.PathValue("id"), MessageId: r.PathValue("message")}
	_, err := a.webhooks.Resend(r.Context(), in)
	a.reply(w, r, http.StatusAccepted, nil, err)
}

func (a *API) recoverSince(w http.ResponseWriter, r *http.Request) {
	in := &webhooksv1.RecoverRequest{}
	if a.read(w, r, in) {
		in.EndpointId = r.PathValue("id")
		res, err := a.webhooks.Recover(r.Context(), in)
		a.reply(w, r, http.StatusAccepted, res, err)
	}
}

// read decodes a JSON body of at most a megabyte into msg, by the contract's
// own field names. It answers 400 itself, and says false, when it can't.
func (a *API) read(w http.ResponseWriter, r *http.Request, msg proto.Message) bool {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 1<<20))
	if err == nil {
		err = protojson.Unmarshal(body, msg)
	}
	if err != nil {
		a.fail(w, r, connect.NewError(connect.CodeInvalidArgument, err))
		return false
	}
	return true
}

// reply answers with err, or with status and res as JSON.
func (a *API) reply(w http.ResponseWriter, r *http.Request, status int, res proto.Message, err error) {
	if err != nil {
		a.fail(w, r, err)
		return
	}
	if res == nil {
		w.WriteHeader(status)
		return
	}
	body, err := protojson.MarshalOptions{UseProtoNames: true, EmitUnpopulated: true}.Marshal(res)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}
