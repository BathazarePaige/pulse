-- name: Invite :one
INSERT INTO invitations (tenant_id, email, role, role_id, token_hash, invited_by, expires_at)
VALUES ($1, $2, $3, $4, $5, $6, $7)
ON CONFLICT (tenant_id, email) DO UPDATE
SET role = excluded.role, role_id = excluded.role_id, token_hash = excluded.token_hash,
    invited_by = excluded.invited_by, expires_at = excluded.expires_at, created_at = now()
RETURNING id;

-- name: ListInvitations :many
SELECT i.id, i.email, i.expires_at, coalesce(i.role, r.name)::text AS role, u.email AS invited_by
FROM invitations i
JOIN users u ON u.id = i.invited_by
LEFT JOIN roles r ON r.tenant_id = i.tenant_id AND r.id = i.role_id
WHERE i.tenant_id = $1 AND i.expires_at > now()
ORDER BY i.created_at;

-- name: RevokeInvitation :execrows
DELETE FROM invitations WHERE tenant_id = $1 AND id = $2;

-- name: UseInvitation :one
DELETE FROM invitations
WHERE tenant_id = $1 AND token_hash = $2 AND expires_at > now()
RETURNING email, role, role_id;
