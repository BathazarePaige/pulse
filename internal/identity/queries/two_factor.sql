-- name: StartTOTP :execrows
-- A new secret replaces one that was never confirmed. A confirmed one stays.
INSERT INTO totp_secrets (user_id, secret_sealed)
VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE
SET secret_sealed = excluded.secret_sealed, last_step = 0, created_at = now()
WHERE totp_secrets.confirmed_at IS NULL;

-- name: GetTOTP :one
SELECT secret_sealed, confirmed_at FROM totp_secrets WHERE user_id = $1;

-- name: UseTOTPStep :execrows
-- A step only goes up. The same code again, or an older one, changes no row.
UPDATE totp_secrets SET last_step = $2 WHERE user_id = $1 AND last_step < $2;

-- name: ConfirmTOTP :exec
UPDATE totp_secrets SET confirmed_at = now() WHERE user_id = $1;

-- name: AddRecoveryCodes :exec
INSERT INTO recovery_codes (user_id, code_hash)
SELECT $1, unnest(sqlc.arg(hashes)::bytea[]);

-- name: UseRecoveryCode :execrows
DELETE FROM recovery_codes WHERE user_id = $1 AND code_hash = $2;
