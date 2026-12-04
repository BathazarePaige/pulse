package audit

import (
	"context"
	"uuid"

	"connectrpc.com/connect"
	"github.com/jackc/pgx/v5"

	auditv1 "github.com/dev-marker/pulse/gen/pulse/audit/v1"
	"github.com/dev-marker/pulse/gen/pulse/audit/v1/auditv1connect"
	"github.com/dev-marker/pulse/internal/platform/audit"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/paging"
	"github.com/dev-marker/pulse/internal/platform/server"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// Staff serves audit's StaffService: the newest entries of any trail, for
// Pulse's own staff. The nil organization is Pulse's own trail, where the
// changes that belong to no tenant are kept.
type Staff struct {
	store *Store
}

// NewStaff returns audit's handler for staff.
func NewStaff(store *Store) *Staff {
	return &Staff{store: store}
}

// MountStaff serves the calls only Pulse's staff can make.
func MountStaff(srv *server.Server, h *Staff, opts connect.HandlerOption) {
	srv.Handle(auditv1connect.NewStaffServiceHandler(h, opts))
}

// ListRecentEntries is the newest entries of one trail. Reading a customer's
// trail is an entry in it, like the customer's own searches.
func (h *Staff) ListRecentEntries(
	ctx context.Context, req *auditv1.ListRecentEntriesRequest,
) (*auditv1.ListRecentEntriesResponse, error) {
	org, err := uuid.Parse(req.GetOrganizationId())
	if err != nil {
		return nil, invalid("organization_id must be an organization's ID, or the nil UUID")
	}
	n, err := paging.Size(req.GetPageSize())
	if err != nil {
		return nil, invalid(err.Error())
	}
	ctx = tenant.With(ctx, org)
	if org == uuid.Nil() {
		ctx = tenant.Platform(ctx)
	}
	record := func(tx pgx.Tx) error {
		if org == uuid.Nil() {
			return nil // Pulse's own trail: only staff read it
		}
		return audit.Record(ctx, tx, events.AuditAudit, "audit.searched", trail(ctx))
	}
	entries, err := h.store.Entries(ctx, Filter{}, 0, n, record)
	if err != nil {
		return nil, failed(err)
	}
	res := &auditv1.ListRecentEntriesResponse{}
	for _, e := range entries {
		res.Entries = append(res.Entries, public(e))
	}
	return res, nil
}
