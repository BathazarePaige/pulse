-- name: ListMembers :many
SELECT m.id, m.email, m.user_id, m.created_at,
       coalesce(m.role, r.name)::text AS role, r.permissions
FROM members m
LEFT JOIN roles r ON r.tenant_id = m.tenant_id AND r.id = m.role_id
WHERE m.tenant_id = $1
ORDER BY m.created_at;

-- name: GetMember :one
SELECT m.id, m.email, m.user_id, m.created_at,
       coalesce(m.role, r.name)::text AS role, r.permissions
FROM members m
LEFT JOIN roles r ON r.tenant_id = m.tenant_id AND r.id = m.role_id
WHERE m.tenant_id = $1 AND m.id = $2;

-- name: AddMember :one
INSERT INTO members (tenant_id, user_id, email, role, role_id)
VALUES ($1, $2, $3, $4, $5)
RETURNING id;

-- name: IsMemberEmail :one
SELECT EXISTS (SELECT 1 FROM members WHERE tenant_id = $1 AND email = $2);

-- name: LockOwners :many
SELECT id FROM members WHERE tenant_id = $1 AND role = 'owner' FOR UPDATE;

-- name: SetMemberRole :exec
UPDATE members SET role = $3, role_id = $4 WHERE tenant_id = $1 AND id = $2;

-- name: DeleteMember :one
DELETE FROM members WHERE tenant_id = $1 AND id = $2 RETURNING user_id;

-- name: DeleteSessionsIn :exec
DELETE FROM sessions WHERE user_id = $1 AND organization_id = $2;
