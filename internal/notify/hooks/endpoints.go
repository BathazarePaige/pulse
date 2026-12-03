package hooks

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"time"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"google.golang.org/protobuf/types/known/timestamppb"

	webhooksv1 "github.com/dev-marker/pulse/gen/pulse/webhooks/v1"
	"github.com/dev-marker/pulse/gen/pulse/webhooks/v1/webhooksv1connect"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/crypt"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
	"github.com/dev-marker/pulse/internal/platform/webhook"
)

// Handler serves WebhookService, the contract in webhooks.proto.
type Handler struct {
	db      *pgxpool.Pool
	keys    *crypt.Keys   // notify's data keys, which seal every endpoint's secret
	http    bool          // plain http:// endpoints are allowed: on a laptop only
	overlap time.Duration // how long a rotated secret still signs
}

// NewHandler returns a Handler on db. http allows endpoints without TLS.
func NewHandler(db *pgxpool.Pool, keys *crypt.Keys, http bool, overlap time.Duration) *Handler {
	return &Handler{db: db, keys: keys, http: http, overlap: overlap}
}

// Mount serves the handler on srv, behind the kit's options.
func Mount(srv *server.Server, h *Handler, opts connect.HandlerOption) {
	srv.Handle(webhooksv1connect.NewWebhookServiceHandler(h, opts))
}

// checkURL is what an endpoint's address must look like when it's saved.
// Where it really leads is decided later, by the guard, at every attempt.
func (h *Handler) checkURL(raw string) error {
	u, err := url.Parse(raw)
	switch {
	case err != nil || !u.IsAbs() || u.Hostname() == "":
		return invalid("the URL must be absolute, like https://example.com/hooks")
	case u.User != nil:
		return invalid("the URL can't carry a user name or a password")
	case u.Scheme != "https" && !(h.http && u.Scheme == "http"):
		return invalid("the URL must start with https://")
	}
	return nil
}

// checkTypes refuses a type we don't send.
func checkTypes(types []string) error {
	for _, t := range types {
		if !slices.Contains(Types, t) {
			return invalid("there's no event type called " + t)
		}
	}
	return nil
}

func (h *Handler) CreateEndpoint(
	ctx context.Context, req *webhooksv1.CreateEndpointRequest,
) (*webhooksv1.CreateEndpointResponse, error) {
	if err := errors.Join(h.checkURL(req.GetUrl()), checkTypes(req.GetTypes())); err != nil {
		return nil, err
	}
	secret := webhook.NewSecret()
	var e endpoint
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		id := uuid.NewV7()
		sealed, err := h.keys.Seal(ctx, secretOf(org, id), secret)
		if err != nil {
			return err
		}
		const add = `INSERT INTO webhook_endpoints (id, tenant_id, url, description, types, secret_sealed)
			VALUES ($1, $2, $3, $4, $5, $6) RETURNING ` + columns
		e, err = one(tx.Query(ctx, add, id, org, req.GetUrl(), req.GetDescription(), types(req), sealed))
		if err != nil {
			return err
		}
		return audit.Record(ctx, tx, events.NotifyAudit, "webhook_endpoint.created", e.target(),
			audit.Changed("url", "", e.URL))
	})
	if err != nil {
		return nil, err
	}
	return &webhooksv1.CreateEndpointResponse{Endpoint: e.proto(), Secret: secret}, nil
}

func (h *Handler) ListEndpoints(
	ctx context.Context, _ *webhooksv1.ListEndpointsRequest,
) (*webhooksv1.ListEndpointsResponse, error) {
	res := &webhooksv1.ListEndpointsResponse{}
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		const list = "SELECT " + columns + " FROM webhook_endpoints WHERE tenant_id = $1 ORDER BY id"
		rows, _ := tx.Query(ctx, list, org)
		all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[endpoint])
		for _, e := range all {
			res.Endpoints = append(res.Endpoints, e.proto())
		}
		return err
	})
	return res, err
}

func (h *Handler) GetEndpoint(
	ctx context.Context, req *webhooksv1.GetEndpointRequest,
) (*webhooksv1.GetEndpointResponse, error) {
	const get = "SELECT " + columns + " FROM webhook_endpoints WHERE tenant_id = $1 AND id = $2"
	e, err := h.change(ctx, "", req.GetId(), get)
	return &webhooksv1.GetEndpointResponse{Endpoint: e.proto()}, err
}

func (h *Handler) UpdateEndpoint(
	ctx context.Context, req *webhooksv1.UpdateEndpointRequest,
) (*webhooksv1.UpdateEndpointResponse, error) {
	if err := errors.Join(h.checkURL(req.GetUrl()), checkTypes(req.GetTypes())); err != nil {
		return nil, err
	}
	const update = `UPDATE webhook_endpoints SET url = $3, description = $4, types = $5, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 RETURNING ` + columns
	e, err := h.change(ctx, "webhook_endpoint.changed", req.GetId(), update,
		req.GetUrl(), req.GetDescription(), types(req))
	return &webhooksv1.UpdateEndpointResponse{Endpoint: e.proto()}, err
}

func (h *Handler) DeleteEndpoint(
	ctx context.Context, req *webhooksv1.DeleteEndpointRequest,
) (*webhooksv1.DeleteEndpointResponse, error) {
	const del = "DELETE FROM webhook_endpoints WHERE tenant_id = $1 AND id = $2 RETURNING " + columns
	_, err := h.change(ctx, "webhook_endpoint.deleted", req.GetId(), del)
	return &webhooksv1.DeleteEndpointResponse{}, err
}

// EnableEndpoint turns an endpoint back on. What it missed stays failed,
// until somebody recovers it.
func (h *Handler) EnableEndpoint(
	ctx context.Context, req *webhooksv1.EnableEndpointRequest,
) (*webhooksv1.EnableEndpointResponse, error) {
	const on = `UPDATE webhook_endpoints
		SET disabled_at = NULL, disabled_why = NULL, failing_since = NULL, updated_at = now()
		WHERE tenant_id = $1 AND id = $2 RETURNING ` + columns
	e, err := h.change(ctx, "webhook_endpoint.enabled", req.GetId(), on)
	return &webhooksv1.EnableEndpointResponse{Endpoint: e.proto()}, err
}

// GetSecret shows an endpoint's secret again, to somebody who manages
// webhooks. It's never in a list.
func (h *Handler) GetSecret(
	ctx context.Context, req *webhooksv1.GetSecretRequest,
) (*webhooksv1.GetSecretResponse, error) {
	var secret string
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		id, err := parse(req.GetId())
		if err != nil {
			return err
		}
		var sealed string
		const get = "SELECT secret_sealed FROM webhook_endpoints WHERE tenant_id = $1 AND id = $2"
		if err := found(tx.QueryRow(ctx, get, org, id).Scan(&sealed)); err != nil {
			return err
		}
		if secret, err = h.keys.Open(ctx, secretOf(org, id), sealed); err != nil {
			return err
		}
		// Who has seen a secret is worth knowing. The secret itself never is.
		seen := audit.Target{Kind: "webhook_endpoint", ID: id.String()}
		return audit.Record(ctx, tx, events.NotifyAudit, "webhook_secret.viewed", seen)
	})
	return &webhooksv1.GetSecretResponse{Secret: secret}, err
}

// RotateSecret gives an endpoint a new secret now. Until the overlap is over,
// every request carries a signature made with each, so a receiver that still
// has the old one keeps working while its owner rolls the new one out.
func (h *Handler) RotateSecret(
	ctx context.Context, req *webhooksv1.RotateSecretRequest,
) (*webhooksv1.RotateSecretResponse, error) {
	secret := webhook.NewSecret()
	var until time.Time
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		id, err := parse(req.GetId())
		if err != nil {
			return err
		}
		var sealed string
		const get = "SELECT secret_sealed FROM webhook_endpoints WHERE tenant_id = $1 AND id = $2 FOR UPDATE"
		if err := found(tx.QueryRow(ctx, get, org, id).Scan(&sealed)); err != nil {
			return err
		}
		// The column is sealed in with the value, so the old secret can't just
		// be copied across. It's opened, and sealed again as the old one.
		old, err := h.keys.Open(ctx, secretOf(org, id), sealed)
		if err != nil {
			return err
		}
		oldSealed, err := h.keys.Seal(ctx, oldSecretOf(org, id), old)
		if err != nil {
			return err
		}
		newSealed, err := h.keys.Seal(ctx, secretOf(org, id), secret)
		if err != nil {
			return err
		}
		const rotate = `UPDATE webhook_endpoints
			SET secret_sealed = $3, old_secret_sealed = $4,
				old_until = now() + $5 * interval '1 second', updated_at = now()
			WHERE tenant_id = $1 AND id = $2 RETURNING old_until`
		err = tx.QueryRow(ctx, rotate, org, id, newSealed, oldSealed, h.overlap.Seconds()).Scan(&until)
		if err != nil {
			return err
		}
		rotated := audit.Target{Kind: "webhook_endpoint", ID: id.String()}
		return audit.Record(ctx, tx, events.NotifyAudit, "webhook_secret.rotated", rotated)
	})
	return &webhooksv1.RotateSecretResponse{Secret: secret, OldUntil: timestamppb.New(until)}, err
}

// secretOf and oldSecretOf are where an endpoint's two secrets are sealed.
func secretOf(org, id uuid.UUID) crypt.Field {
	return crypt.Field{Tenant: org, Table: "webhook_endpoints", Column: "secret", Row: id.String()}
}

func oldSecretOf(org, id uuid.UUID) crypt.Field {
	return crypt.Field{Tenant: org, Table: "webhook_endpoints", Column: "old_secret", Row: id.String()}
}

// endpoint is a row of webhook_endpoints, without its secrets.
type endpoint struct {
	ID          uuid.UUID
	URL         string
	Description string
	Types       []string
	DisabledAt  *time.Time
	DisabledWhy *string
	CreatedAt   time.Time
}

// columns are an endpoint's, in the order of its struct.
const columns = "id, url, description, types, disabled_at, disabled_why, created_at"

// target is an endpoint as the trail names it: by its address.
func (e endpoint) target() audit.Target {
	return audit.Target{Kind: "webhook_endpoint", ID: e.ID.String(), Name: e.URL}
}

func (e endpoint) proto() *webhooksv1.Endpoint {
	if e.ID == (uuid.UUID{}) {
		return nil
	}
	p := &webhooksv1.Endpoint{
		Id: e.ID.String(), Url: e.URL, Description: e.Description, Types: e.Types,
		Enabled: e.DisabledAt == nil, CreatedAt: timestamppb.New(e.CreatedAt),
	}
	if e.DisabledAt != nil {
		p.DisabledAt, p.DisabledWhy = timestamppb.New(*e.DisabledAt), *e.DisabledWhy
	}
	return p
}

// one reads exactly one endpoint: not_found when there isn't one.
func one(rows pgx.Rows, err error) (endpoint, error) {
	if err != nil {
		return endpoint{}, err
	}
	e, err := pgx.CollectExactlyOneRow(rows, pgx.RowToStructByPos[endpoint])
	return e, found(err)
}

// change runs query on one of the caller's endpoints, with the organization
// and the endpoint's ID as $1 and $2, and reads the endpoint it returns. An
// action puts it in the trail, in the same transaction; a read has none.
func (h *Handler) change(ctx context.Context, action, id, query string, args ...any) (endpoint, error) {
	var e endpoint
	err := h.inTx(ctx, func(tx pgx.Tx, org uuid.UUID) error {
		eid, err := parse(id)
		if err != nil {
			return err
		}
		e, err = one(tx.Query(ctx, query, append([]any{org, eid}, args...)...))
		if err != nil || action == "" {
			return err
		}
		return audit.Record(ctx, tx, events.NotifyAudit, action, e.target())
	})
	return e, err
}

// inTx runs fn in a transaction of the caller's organization.
func (h *Handler) inTx(ctx context.Context, fn func(tx pgx.Tx, org uuid.UUID) error) error {
	org, ok := tenant.From(ctx)
	if !ok {
		return connect.NewError(connect.CodePermissionDenied, errors.New("this call is for an organization"))
	}
	return tenant.InTx(ctx, h.db, func(tx pgx.Tx) error { return fn(tx, org) })
}

// types is the types a request asks for, never nil: none is every type, and
// the column says so with {}.
func types(req interface{ GetTypes() []string }) []string {
	if t := req.GetTypes(); t != nil {
		return t
	}
	return []string{}
}

func parse(id string) (uuid.UUID, error) {
	u, err := uuid.Parse(id)
	if err != nil {
		return u, invalid("that isn't an ID")
	}
	return u, nil
}

// found turns no rows into not_found.
func found(err error) error {
	if errors.Is(err, pgx.ErrNoRows) {
		return connect.NewError(connect.CodeNotFound, errors.New("there's no such endpoint"))
	}
	return err
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}
