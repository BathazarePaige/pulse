-- name: CreateUser :one
INSERT INTO users (email, password_hash)
VALUES ($1, $2)
RETURNING *;

-- name: GetUserByEmail :one
SELECT * FROM users WHERE lower(email) = lower($1);

-- name: SetPasswordHash :exec
UPDATE users SET password_hash = $2 WHERE id = $1;

-- name: GetOrganizationBySlug :one
SELECT * FROM organizations WHERE slug = $1;

-- name: CreateVerifiedUser :one
INSERT INTO users (email, password_hash, verified_at)
VALUES ($1, $2, now())
RETURNING *;

-- name: GetUser :one
SELECT * FROM users WHERE id = $1;

-- name: IsMember :one
SELECT EXISTS (SELECT 1 FROM members WHERE tenant_id = $1 AND user_id = $2);

-- name: GetMembership :one
SELECT coalesce(m.role, r.name)::text AS role, r.permissions
FROM members m
LEFT JOIN roles r ON r.tenant_id = m.tenant_id AND r.id = m.role_id
WHERE m.tenant_id = $1 AND m.user_id = $2;

-- name: CreateSession :exec
INSERT INTO sessions (token_hash, user_id, organization_id, expires_at, via, second_factor)
VALUES ($1, $2, $3, $4, $5, $6);

-- name: GetSession :one
SELECT s.user_id, s.organization_id, s.expires_at, s.via, s.second_factor, u.email, u.verified_at,
    o.state
FROM sessions s
JOIN users u ON u.id = s.user_id
JOIN organizations o ON o.id = s.organization_id
WHERE s.token_hash = $1 AND s.expires_at > now();

-- name: DeleteSession :exec
DELETE FROM sessions WHERE token_hash = $1;

-- name: DeleteUserSessions :exec
DELETE FROM sessions WHERE user_id = $1;

-- name: CreateEmailToken :exec
INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at)
VALUES ($1, $2, $3, $4);

-- name: UseEmailToken :one
DELETE FROM email_tokens
WHERE token_hash = $1 AND purpose = $2 AND expires_at > now()
RETURNING user_id;

-- name: MarkVerified :exec
UPDATE users SET verified_at = now() WHERE id = $1 AND verified_at IS NULL;
