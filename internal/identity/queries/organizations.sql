-- name: CreateOrganization :exec
INSERT INTO organizations (id, name, slug, created_at)
VALUES ($1, $2, $3, $4);

-- name: GetOrganization :one
SELECT * FROM organizations WHERE id = $1;

-- name: SetStanding :exec
-- Billing's word on an organization, unless we've heard a newer one: events
-- can arrive out of order.
INSERT INTO standings (organization_id, suspended, changed_at) VALUES ($1, $2, $3)
ON CONFLICT (organization_id) DO UPDATE SET suspended = $2, changed_at = $3
WHERE standings.changed_at < $3;
