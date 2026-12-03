-- name: CreateOrganization :exec
INSERT INTO organizations (id, name, slug, created_at)
VALUES ($1, $2, $3, $4);

-- name: GetOrganization :one
SELECT * FROM organizations WHERE id = $1;

