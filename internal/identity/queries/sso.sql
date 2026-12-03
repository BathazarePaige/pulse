-- name: SetSSOConnection :exec
INSERT INTO sso_connections
    (tenant_id, issuer, client_id, client_secret_sealed, default_role, default_role_id, enforced)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (tenant_id) DO UPDATE
SET issuer = excluded.issuer, client_id = excluded.client_id,
    client_secret_sealed = excluded.client_secret_sealed, default_role = excluded.default_role,
    default_role_id = excluded.default_role_id, enforced = excluded.enforced;

-- name: GetSSOConnection :one
SELECT c.issuer, c.client_id, c.client_secret_sealed, c.enforced, c.default_role_id,
       coalesce(c.default_role, r.name)::text AS default_role, r.permissions
FROM sso_connections c
LEFT JOIN roles r ON r.tenant_id = c.tenant_id AND r.id = c.default_role_id
WHERE c.tenant_id = $1;

-- name: DeleteSSOConnection :execrows
DELETE FROM sso_connections WHERE tenant_id = $1;

-- name: GetSSOIdentity :one
SELECT user_id FROM sso_identities WHERE tenant_id = $1 AND issuer = $2 AND subject = $3;

-- name: AddSSOIdentity :exec
INSERT INTO sso_identities (tenant_id, issuer, subject, user_id)
VALUES ($1, $2, $3, $4);

-- name: CreateSSOUser :one
-- Somebody who only ever logs in through their company has no password. The
-- empty hash matches none. Their provider has checked the address.
INSERT INTO users (email, password_hash, verified_at)
VALUES ($1, '', now())
RETURNING *;

-- name: EndMemberSessions :exec
-- Everybody in an organization is logged out, except its owners.
DELETE FROM sessions s
USING members m
WHERE s.organization_id = $1 AND m.tenant_id = $1 AND m.user_id = s.user_id
  AND m.role IS DISTINCT FROM 'owner';

-- name: GetMemberUser :one
SELECT user_id FROM members WHERE tenant_id = $1 AND email = $2;
