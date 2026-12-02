package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// Welcome sends the owner of a new organization their first email from us.
type Welcome struct {
	mailer Mailer
}

// NewWelcome returns the handler for pulse.identity.organization.created.
func NewWelcome(mailer Mailer) *Welcome {
	return &Welcome{mailer: mailer}
}

// Handle is an events.Handler. It writes nothing of its own yet, so it has no
// use for the transaction. The email is the last thing that happens before the
// commit: if sending fails, the event isn't recorded, and it comes back.
func (w *Welcome) Handle(ctx context.Context, _ pgx.Tx, e events.Event) error {
	var created identityv1.OrganizationCreated
	if err := e.Decode(&created); err != nil {
		return err
	}
	return w.mailer.Send(ctx, created.GetOwnerEmail(),
		"Welcome to Pulse, "+created.GetName(), welcomeEmail(created.GetName()))
}
