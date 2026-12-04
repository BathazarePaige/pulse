package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Access is the handler for Pulse's staff working inside an organization: its
// owners hear when it starts, who, why and until when, and when it ends.
func Access(ctx context.Context, tx pgx.Tx, e events.Event) error {
	org, err := orgName(ctx, tx)
	if err != nil {
		return err
	}
	var a identityv1.Access
	if err := e.Decode(&a); err != nil {
		return err
	}
	if e.Type == events.AccessEnded {
		out := Staffed{Org: org, Staff: a.GetStaff(), Reason: a.GetReason()}
		return Notify(ctx, tx, StaffOut, out, e.Time)
	}
	in := Staffed{Org: org, Staff: a.GetStaff(), Reason: a.GetReason(), Until: a.GetUntil().AsTime()}
	return Notify(ctx, tx, StaffIn, in, e.Time)
}
