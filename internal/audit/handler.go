package audit

import (
	"context"
	"errors"
	"fmt"
	"time"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"
	"google.golang.org/protobuf/types/known/timestamppb"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/internal/audit/chain"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/paging"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Handler serves AuditService, the contract in audit.proto.
type Handler struct {
	store *Store
}

// NewHandler returns a Handler that reads the trails in store.
func NewHandler(store *Store) *Handler {
	return &Handler{store: store}
}

// Mount serves audit's contract on srv, behind opts.
func Mount(srv *server.Server, h *Handler, opts connect.HandlerOption) {
	srv.Handle(auditv1connect.NewAuditServiceHandler(h, opts))
}

// ListEntries returns a page of the calling organization's trail. Reading
// the trail is in the trail: the first page of every search is an entry.
func (h *Handler) ListEntries(
	ctx context.Context, req *auditv1.ListEntriesRequest,
) (*auditv1.ListEntriesResponse, error) {
	n, err := paging.Size(req.GetPageSize())
	if err != nil {
		return nil, invalid(err.Error())
	}
	before, more, err := paging.LastSeq(req.GetPageToken())
	if err != nil {
		return nil, invalid(err.Error())
	}
	f := Filter{Actor: req.GetActor(), Action: req.GetAction(), Target: req.GetTarget()}
	if req.GetFrom() != nil {
		f.From = req.GetFrom().AsTime()
	}
	if req.GetTo() != nil {
		f.To = req.GetTo().AsTime()
	}
	record := func(tx pgx.Tx) error {
		if more {
			return nil // the next page of a search we've written down
		}
		return audit.Record(ctx, tx, events.AuditAudit, "audit.searched", trail(ctx), searched(f)...)
	}
	entries, err := h.store.Entries(ctx, f, before, n+1, record)
	if err != nil {
		return nil, failed(err)
	}
	res := &auditv1.ListEntriesResponse{}
	if len(entries) > n {
		entries = entries[:n]
		res.NextPageToken = paging.SeqToken(entries[n-1].Seq)
	}
	for _, e := range entries {
		res.Entries = append(res.Entries, public(e))
	}
	return res, nil
}

// ExportEntries streams a range of the calling organization's trail. That an
// export happened is written down and committed before its first line goes.
func (h *Handler) ExportEntries(
	ctx context.Context, req *auditv1.ExportEntriesRequest,
	stream *connect.ServerStream[auditv1.ExportEntriesResponse],
) error {
	from, to := time.Time{}, time.Now().Add(time.Hour)
	if req.GetFrom() != nil {
		from = req.GetFrom().AsTime()
	}
	if req.GetTo() != nil {
		to = req.GetTo().AsTime()
	}
	err := tenant.InTx(ctx, h.store.db, func(tx pgx.Tx) error {
		asked := audit.Changed("range", "", from.Format(time.RFC3339)+" to "+to.Format(time.RFC3339))
		return audit.Record(ctx, tx, events.AuditAudit, "audit.exported", trail(ctx), asked)
	})
	if err != nil {
		return failed(err)
	}
	err = h.store.Export(ctx, from, to, func(line []byte) error {
		return stream.Send(&auditv1.ExportEntriesResponse{Line: string(line)})
	})
	return failed(err)
}

// VerifyTrail walks the calling organization's whole trail.
func (h *Handler) VerifyTrail(
	ctx context.Context, _ *auditv1.VerifyTrailRequest,
) (*auditv1.VerifyTrailResponse, error) {
	v, err := h.store.Verify(ctx)
	if err != nil {
		return nil, failed(err)
	}
	return &auditv1.VerifyTrailResponse{
		Intact: v.Intact, Entries: v.Entries, BrokenAt: v.BrokenAt, Problem: v.Problem,
		Checkpoints: v.Checkpoints,
	}, nil
}

// ListSigningKeys publishes the public half of our signing key.
func (h *Handler) ListSigningKeys(
	context.Context, *auditv1.ListSigningKeysRequest,
) (*auditv1.ListSigningKeysResponse, error) {
	res := &auditv1.ListSigningKeysResponse{}
	for id, pub := range h.store.signer.Keys() {
		res.Keys = append(res.Keys, &auditv1.SigningKey{Id: id, PublicKey: pub})
	}
	return res, nil
}

// trail is the target of a read: the organization's own trail.
func trail(ctx context.Context) audit.Target {
	org, _ := tenant.From(ctx)
	return audit.Target{Kind: "audit_trail", ID: org.String(), Name: "the audit trail"}
}

// searched is what a search asked for, written as changes from nothing.
func searched(f Filter) []audit.Change {
	var asked []audit.Change
	for _, field := range [][2]string{{"actor", f.Actor}, {"action", f.Action}, {"target", f.Target}} {
		if field[1] != "" {
			asked = append(asked, audit.Changed(field[0], "", field[1]))
		}
	}
	return asked
}

// public is an entry the way the contract says it.
func public(e chain.Entry) *auditv1.Entry {
	out := &auditv1.Entry{
		Seq: e.Seq, Id: e.ID, Time: timestamppb.New(e.Time), Action: e.Action, Service: e.Service,
		Actor:     &auditv1.Party{Kind: e.Actor.Kind, Id: e.Actor.ID, Name: e.Actor.Name},
		Target:    &auditv1.Party{Kind: e.Target.Kind, Id: e.Target.ID, Name: e.Target.Name},
		RequestId: e.RequestID, Address: e.Address, Client: e.Client,
	}
	for _, c := range e.Changes {
		out.Changes = append(out.Changes, &auditv1.Change{Field: c.Field, Before: c.Before, After: c.After})
	}
	return out
}

func invalid(msg string) error {
	return connect.NewError(connect.CodeInvalidArgument, errors.New(msg))
}

// failed is a store's error as the caller should see it.
func failed(err error) error {
	if errors.Is(err, tenant.ErrNoTenant) {
		return connect.NewError(connect.CodePermissionDenied, fmt.Errorf("this call needs a tenant"))
	}
	return err
}
