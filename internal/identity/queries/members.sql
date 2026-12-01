-- name: AddMember :one
INSERT INTO members (tenant_id, email, role)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListMembers :many
SELECT * FROM members WHERE tenant_id = $1 ORDER BY created_at;
