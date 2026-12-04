// Package admin is the service only Pulse's own staff can reach. It knows
// who they are and what their role lets them do, signs their tokens, and asks
// the service that owns each piece of a customer's data: it keeps none itself.
package admin

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"time"
	"uuid"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/dev-marker/pulse/internal/platform/authz"
)

// Staff is a member of Pulse's staff, and what their role lets them do.
type Staff struct {
	ID          uuid.UUID `json:"id"`
	Email       string    `json:"email"`
	Name        string    `json:"name"`
	Role        string    `json:"role"`
	Permissions []string  `json:"permissions"`
}

var (
	// ErrNotStaff is somebody the identity provider knows, who isn't on our staff.
	ErrNotStaff = errors.New("admin: not on Pulse's staff")
	// ErrNoSession is a cookie that's unknown, or too old.
	ErrNoSession = errors.New("admin: no session")
)

// SessionLife is how long a staff session lasts: a working day, no more.
const SessionLife = 8 * time.Hour

// Store is admin's own small database: staff, their sessions, and their accesses.
type Store struct {
	db *pgxpool.Pool
}

// NewStore returns a Store on db.
func NewStore(db *pgxpool.Pool) *Store {
	return &Store{db: db}
}

// SignIn starts a session for the member of staff with this address, when
// the identity provider vouches for it. It returns the session's token.
func (s *Store) SignIn(ctx context.Context, email string) (Staff, string, error) {
	var who Staff
	token := rand.Text()
	err := pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		const find = `UPDATE staff SET signed_in_at = now()
			WHERE lower(email) = lower($1) AND left_at IS NULL
			RETURNING id, email, name, role`
		err := tx.QueryRow(ctx, find, email).Scan(&who.ID, &who.Email, &who.Name, &who.Role)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotStaff
		}
		if err != nil {
			return err
		}
		const start = "INSERT INTO sessions (token_hash, staff_id, expires_at) VALUES ($1, $2, $3)"
		_, err = tx.Exec(ctx, start, hash(token), who.ID, time.Now().Add(SessionLife))
		return err
	})
	who.Permissions, _ = authz.StaffRole(who.Role)
	return who, token, err
}

// Session returns the member of staff a session's token belongs to.
func (s *Store) Session(ctx context.Context, token string) (Staff, error) {
	var who Staff
	const find = `SELECT s.id, s.email, s.name, s.role FROM sessions x JOIN staff s ON s.id = x.staff_id
		WHERE x.token_hash = $1 AND x.expires_at > now() AND s.left_at IS NULL`
	err := s.db.QueryRow(ctx, find, hash(token)).Scan(&who.ID, &who.Email, &who.Name, &who.Role)
	if errors.Is(err, pgx.ErrNoRows) {
		return who, ErrNoSession
	}
	who.Permissions, _ = authz.StaffRole(who.Role)
	return who, err
}

func hash(token string) []byte {
	sum := sha256.Sum256([]byte(token))
	return sum[:]
}
