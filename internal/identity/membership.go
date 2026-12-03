package identity

import (
	"context"
	"uuid"

	"github.com/jackc/pgx/v5"

	identityv1 "github.com/dev-marker/pulse/gen/pulse/identity/v1"
	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/events"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// inTenantTx is inTenant for work that announces what it did: fn gets the
// transaction as well, for the event.
func (s *PostgresStore) inTenantTx(
	ctx context.Context, fn func(tx pgx.Tx, q *db.Queries, org uuid.UUID) error,
) error {
	return tenant.InTx(ctx, s.db, func(tx pgx.Tx) error {
		org, _ := tenant.From(ctx)
		return fn(tx, s.q.WithTx(tx), org)
	})
}

// announce adds an event about a member, read back as the transaction has it
// now, to the transaction that changed them. Other services keep their own
// copy of who's in an organization from these: who, where, in which role.
func announce(ctx context.Context, tx pgx.Tx, q *db.Queries, org, id uuid.UUID, subject string) error {
	m, err := q.GetMember(ctx, db.GetMemberParams{TenantID: org, ID: id})
	if err != nil {
		return err
	}
	membership := &identityv1.Membership{MemberId: id.String(), Email: m.Email, Role: m.Role}
	if m.UserID != nil {
		membership.UserId = m.UserID.String()
	}
	return events.Add(ctx, tx, subject, membership)
}
