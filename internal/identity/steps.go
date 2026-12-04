package identity

import (
	"context"
	"errors"
	"time"

	"go.temporal.io/sdk/temporal"
	"go.temporal.io/sdk/worker"

	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/files"
	"github.com/dev-marker/pulse/internal/platform/tenancy"
)

// Steps is identity's part of a tenant's life: where the organization is. Each
// step is a move in the table, and a move to where it is already does nothing,
// so a step that runs twice does what it did once.
type Steps struct {
	store *PostgresStore
	files files.Store
	links Links
}

// NewSteps returns identity's steps, for its worker. Copies go into files,
// and their links are made with links.
func NewSteps(store *PostgresStore, files files.Store, links Links) *Steps {
	return &Steps{store: store, files: files, links: links}
}

// Register puts identity's steps on its worker, under the names the workflows use.
func (s *Steps) Register(w worker.Registry) {
	tenancy.Register(w, map[tenancy.Step]any{
		tenancy.Activate: s.Activate, tenancy.Fail: s.Fail, tenancy.Closing: s.Closing,
		tenancy.SignOut: s.SignOut, tenancy.Close: s.Close, tenancy.Reopen: s.Reopen,
		tenancy.Expire: s.Expire, tenancy.DestroyIdentityKeys: s.DestroyKeys,
		tenancy.EraseIdentity: s.Erase, tenancy.Erased: s.Erased,
		tenancy.Organizations: s.Organizations, tenancy.SealIdentity: s.Seal,
		tenancy.SealPeople: s.SealPeople, tenancy.ExportIdentity: s.Export,
		tenancy.StartExport: s.StartExport, tenancy.PackExport: s.PackExport,
		tenancy.ExpireExport: s.ExpireExport, tenancy.FailExport: s.FailExport,
		tenancy.Reportable: s.Reportable,
	})
	w.RegisterWorkflow(Onboarding)
	w.RegisterWorkflow(Offboarding)
	w.RegisterWorkflow(Erasure)
	w.RegisterWorkflow(Seal)
	w.RegisterWorkflow(Export)
}

// Activate is the last step of a setup: everything is ready.
func (s *Steps) Activate(ctx context.Context, org tenancy.Org) error {
	return s.move(ctx, org, Active, "set up", nil)
}

// Fail marks a setup that was undone.
func (s *Steps) Fail(ctx context.Context, org tenancy.Org, why string) error {
	return s.move(ctx, org, Failed, why, nil)
}

// Closing is the first step of closing. An owner who closed it has moved it
// already, and a subscription that ended hasn't.
func (s *Steps) Closing(ctx context.Context, org tenancy.Org, why string) error {
	return s.move(ctx, org, Closing, why, nil)
}

// SignOut ends every session in the organization. Its API keys stop working
// on their own: a key only works in an organization that's active or suspended.
func (s *Steps) SignOut(ctx context.Context, org tenancy.Org) error {
	return s.store.q.EndSessionsIn(ctx, org.ID)
}

// Close is the last step of closing: the organization is kept until then.
func (s *Steps) Close(ctx context.Context, org tenancy.Org, until time.Time) error {
	return s.move(ctx, org, Closed, "closed, and kept until "+until.Format(time.DateTime), &until)
}

// Reopen is the last step of bringing an organization back.
func (s *Steps) Reopen(ctx context.Context, org tenancy.Org) error {
	return s.move(ctx, org, Active, "brought back by an owner", nil)
}

// Expire is the end of the grace period. Nothing is deleted here: the
// organization's erasure is a workflow of its own, and this step starts it,
// in the same transaction as the move.
func (s *Steps) Expire(ctx context.Context, org tenancy.Org) error {
	ctx = audit.AsPulse(ctx, "lifecycle")
	err := s.store.Expire(ctx, org.ID, "its grace period ended: it's erased now", time.Now())
	if errors.Is(err, ErrMove) {
		return temporal.NewNonRetryableApplicationError(err.Error(), "move", err)
	}
	return err
}

// move makes a move. One the table doesn't have is final: trying again can't
// make it possible, so Temporal hears that it mustn't.
func (s *Steps) move(ctx context.Context, org tenancy.Org, to State, why string, until *time.Time) error {
	// Nobody asked for this step just now: the workflow did, so Pulse is who moved it.
	ctx = audit.AsPulse(ctx, "lifecycle")
	err := s.store.Keep(ctx, org.ID, to, why, time.Now(), until)
	if errors.Is(err, ErrMove) {
		return temporal.NewNonRetryableApplicationError(err.Error(), "move", err)
	}
	return err
}
