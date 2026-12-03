-- name: CreateAPIKey :one
INSERT INTO api_keys (tenant_id, name, prefix, secret_hash, scopes, created_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: AddAPIKeyPrefix :exec
INSERT INTO api_key_prefixes (prefix, tenant_id) VALUES ($1, $2);

-- name: ListAPIKeys :many
SELECT * FROM api_keys WHERE tenant_id = $1 ORDER BY id DESC;

-- name: RotateAPIKey :one
-- A new secret. The one before keeps working for the overlap, and the one
-- before that stops now.
UPDATE api_keys
SET old_hash = secret_hash, old_until = now() + make_interval(secs => sqlc.arg(overlap)::integer),
    secret_hash = $3
WHERE tenant_id = $1 AND id = $2 AND revoked_at IS NULL
RETURNING *;

-- name: RevokeAPIKey :one
UPDATE api_keys SET revoked_at = coalesce(revoked_at, now())
WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: APIKeyTenant :one
-- Whose key this is, asked before there's a tenant. It's all this table knows.
SELECT tenant_id FROM api_key_prefixes WHERE prefix = $1;

-- name: GetAPIKey :one
SELECT k.*, coalesce(s.suspended, false)::boolean AS suspended
FROM api_keys k LEFT JOIN standings s ON s.organization_id = k.tenant_id
WHERE k.tenant_id = $1 AND k.prefix = $2;

-- name: TouchAPIKey :exec
UPDATE api_keys SET last_used_at = now() WHERE tenant_id = $1 AND id = $2;
