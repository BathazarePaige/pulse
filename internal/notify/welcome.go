package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/usage"
)

// Welcome sends the owner of a new organization their first email from us.
type Welcome struct {
	mailer Mailer
}

// NewWelcome returns the handler for pulse.identity.organization.created.
func NewWelcome(mailer Mailer) *Welcome {
	return &Welcome{mailer: mailer}
}

// Handle is an events.Handler. The email is sent just before the commit: if
// sending fails, the event isn't recorded, and it comes back. An email that
// went out is counted, in the same transaction.
func (w *Welcome) Handle(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var created identityv1.OrganizationCreated
	if err := e.Decode(&created); err != nil {
		return err
	}
	err := w.mailer.Send(ctx, created.GetOwnerEmail(),
		"Welcome to Pulse, "+created.GetName(), welcomeEmail(created.GetName()))
	if err != nil {
		return err
	}
	return usage.Add(ctx, tx, events.NotifyUsage, usage.Emails, 1)
}
