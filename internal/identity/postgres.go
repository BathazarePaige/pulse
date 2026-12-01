package identity

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/tenant"
)

// PostgresStore keeps organizations and their members in identity's own database.
type PostgresStore struct {
	db *pgxpool.Pool
	q  *db.Queries
}

// NewPostgresStore returns a store that runs its queries on pool.
func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore {
	return &PostgresStore{db: pool, q: db.New(pool)}
}

// Create adds org, or returns ErrSlugTaken.
func (s *PostgresStore) Create(ctx context.Context, org Organization) error {
	err := s.q.CreateOrganization(ctx, db.CreateOrganizationParams(org))
	if pgCode(err) == uniqueViolation {
		return ErrSlugTaken
	}
	return err
}

// Get returns the organization with this ID, or ErrNotFound.
func (s *PostgresStore) Get(ctx context.Context, id uuid.UUID) (Organization, error) {
	row, err := s.q.GetOrganization(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Organization{}, ErrNotFound
	}
	return Organization(row), err
}

// AddMember adds a member to the tenant in ctx, or returns ErrMemberExists.
func (s *PostgresStore) AddMember(ctx context.Context, email, role string) (Member, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return Member{}, tenant.ErrNoTenant
	}
	var row db.Member
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) (err error) {
		row, err = s.q.WithTx(tx).AddMember(ctx, db.AddMemberParams{TenantID: org, Email: email, Role: role})
		return err
	})
	switch pgCode(err) {
	case uniqueViolation:
		return Member{}, ErrMemberExists
	case foreignKeyViolation:
		return Member{}, ErrNotFound
	}
	return Member(row), err
}

// ListMembers returns the members of the tenant in ctx, oldest first.
func (s *PostgresStore) ListMembers(ctx context.Context) ([]Member, error) {
	org, ok := tenant.From(ctx)
	if !ok {
		return nil, tenant.ErrNoTenant
	}
	var rows []db.Member
	err := tenant.InTx(ctx, s.db, func(tx pgx.Tx) (err error) {
		rows, err = s.q.WithTx(tx).ListMembers(ctx, org)
		return err
	})
	members := make([]Member, 0, len(rows))
	for _, row := range rows {
		members = append(members, Member(row))
	}
	return members, err
}

// The two ways Postgres refuses a row that we expect.
const (
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
)

// pgCode returns Postgres's own code for err, or "" when err isn't from Postgres.
func pgCode(err error) string {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code
	}
	return ""
}
