package identity

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/identity/db"
	"github.com/dev-marker/pulse/internal/platform/crypt"
)

// PostgresStore keeps organizations and their members in identity's own database.
type PostgresStore struct {
	db   *pgxpool.Pool
	q    *db.Queries
	keys *crypt.Keys // identity's data keys: one per organization, and Pulse's own
}

// NewPostgresStore returns a store that runs its queries on pool, and seals
// secrets with keys.
func NewPostgresStore(pool *pgxpool.Pool, keys *crypt.Keys) *PostgresStore {
	return &PostgresStore{db: pool, q: db.New(pool), keys: keys}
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
	return organization(row), err
}

// organization is the part of a row that the organization handler shows.
func organization(row db.Organization) Organization {
	return Organization{ID: row.ID, Name: row.Name, Slug: row.Slug, CreatedAt: row.CreatedAt}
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
