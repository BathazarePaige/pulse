package notify

import (
	"context"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/platform/events"
)

// SaveContact is the handler for pulse.identity.organization.created. The
// owner who signed up is who we write to about the bills.
func SaveContact(ctx context.Context, tx pgx.Tx, e events.Event) error {
	var created identityv1.OrganizationCreated
	if err := e.Decode(&created); err != nil {
		return err
	}
	const save = `INSERT INTO contacts (tenant_id, organization, email) VALUES ($1, $2, $3)
		ON CONFLICT (tenant_id) DO UPDATE SET organization = $2, email = $3, updated_at = now()`
	_, err := tx.Exec(ctx, save, e.Tenant, created.GetName(), created.GetOwnerEmail())
	return err
}
