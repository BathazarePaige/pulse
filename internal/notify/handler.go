package notify

import (
	"context"
	"errors"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/gen/pulse/notify/v1/notifyv1connect"
	"github.com/dev-marker/pulse/internal/platform/authn"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves NotificationService, the contract in notify.proto.
type Handler struct {
	db  *pgxpool.Pool
	hub *Hub
}

// NewHandler returns a Handler that reads and writes in db, and streams new
// inbox items from hub.
func NewHandler(db *pgxpool.Pool, hub *Hub) *Handler {
	return &Handler{db: db, hub: hub}
}

// Mount serves the handler on srv, behind the kit's options.
func Mount(srv *server.Server, h *Handler, opts connect.HandlerOption) {
	srv.Handle(notifyv1connect.NewNotificationServiceHandler(h, opts))
}

// caller is the organization and the person a call comes from. An inbox and
// preferences are always the caller's own.
func caller(ctx context.Context) (org, user uuid.UUID, err error) {
	org, ok := tenant.From(ctx)
	who, _ := authn.From(ctx)
	if user, err = uuid.Parse(who.Subject); !ok || err != nil {
		err = errors.New("this call is for a person in an organization")
		return org, user, connect.NewError(connect.CodePermissionDenied, err)
	}
	return org, user, nil
}

// inTx runs fn as the caller, in a transaction of their organization.
func (h *Handler) inTx(ctx context.Context, fn func(tx pgx.Tx, org, user uuid.UUID) error) error {
	org, user, err := caller(ctx)
	if err != nil {
		return err
	}
	return tenant.InTx(ctx, h.db, func(tx pgx.Tx) error { return fn(tx, org, user) })
}

// invalid is the error for a request that can't be right.
func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}
