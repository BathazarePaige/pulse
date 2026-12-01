-- name: CreateRole :one
INSERT INTO roles (tenant_id, name, permissions)
VALUES ($1, $2, $3)
RETURNING *;

-- name: ListRoles :many
SELECT * FROM roles WHERE tenant_id = $1 ORDER BY name;

-- name: GetRoleByName :one
SELECT * FROM roles WHERE tenant_id = $1 AND name = $2;

-- name: UpdateRole :one
UPDATE roles SET permissions = $3 WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: DeleteRole :execrows
DELETE FROM roles WHERE tenant_id = $1 AND id = $2;
