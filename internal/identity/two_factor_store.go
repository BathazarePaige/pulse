package identity

import (
	"context"
	"errors"
	"uuid"

	"github.com/jackc/pgx/v5"

	"github.com/dev-marker/pulse/internal/identity/db"
)

// What the two-factor calls can say went wrong.
var (
	ErrTwoFactorOn = errors.New("two-factor is already on for this account")
	ErrNoSecret    = errors.New("ask for a secret first")
	ErrBadCode     = errors.New("wrong code")
)

// User returns the user with this ID, or ErrNoUser.
func (s *PostgresStore) User(ctx context.Context, id uuid.UUID) (User, error) {
	row, err := s.q.GetUser(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return User{}, ErrNoUser
	}
	return User(row), err
}

// StartTOTP keeps a new secret for a user. Until a first code confirms it, it
// can be replaced. After that it's ErrTwoFactorOn.
func (s *PostgresStore) StartTOTP(ctx context.Context, userID uuid.UUID, secret string) error {
	sealed, err := s.keys.Seal(ctx, totpSecretOf(userID), secret)
	if err != nil {
		return err
	}
	n, err := s.q.StartTOTP(ctx, db.StartTOTPParams{UserID: userID, SecretSealed: sealed})
	if err == nil && n == 0 {
		return ErrTwoFactorOn
	}
	return err
}

// TOTP returns a user's secret, and whether a first code has confirmed it.
// Somebody who never asked for one has the empty secret.
func (s *PostgresStore) TOTP(ctx context.Context, userID uuid.UUID) (secret string, on bool, err error) {
	row, err := s.q.GetTOTP(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	secret, err = s.keys.Open(ctx, totpSecretOf(userID), row.SecretSealed)
	return secret, row.ConfirmedAt != nil, err
}

// UseTOTPStep remembers that a code for this step was accepted. It's
// ErrBadCode when that step, or a later one, has been used before.
func (s *PostgresStore) UseTOTPStep(ctx context.Context, userID uuid.UUID, step int64) error {
	n, err := s.q.UseTOTPStep(ctx, db.UseTOTPStepParams{UserID: userID, LastStep: step})
	if err == nil && n == 0 {
		return ErrBadCode
	}
	return err
}

// ConfirmTOTP turns two-factor on: the step of the first code is used up, and
// the hashes of the recovery codes are stored, together or not at all.
func (s *PostgresStore) ConfirmTOTP(
	ctx context.Context, userID uuid.UUID, step int64, hashes [][]byte,
) error {
	return pgx.BeginFunc(ctx, s.db, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		n, err := q.UseTOTPStep(ctx, db.UseTOTPStepParams{UserID: userID, LastStep: step})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrBadCode
		}
		if err := q.ConfirmTOTP(ctx, userID); err != nil {
			return err
		}
		return q.AddRecoveryCodes(ctx, db.AddRecoveryCodesParams{UserID: userID, Hashes: hashes})
	})
}

// UseRecoveryCode deletes a recovery code. It's ErrBadCode for a code the user
// doesn't have, and that includes one they've used.
func (s *PostgresStore) UseRecoveryCode(ctx context.Context, userID uuid.UUID, hash []byte) error {
	n, err := s.q.UseRecoveryCode(ctx, db.UseRecoveryCodeParams{UserID: userID, CodeHash: hash})
	if err == nil && n == 0 {
		return ErrBadCode
	}
	return err
}
