-- name: LockOrganization :one
-- The organization as it is, held until the transaction ends, so two moves
-- take turns.
SELECT * FROM organizations WHERE id = $1 FOR UPDATE;

-- name: SetState :exec
-- kept_until is only ever set while an organization is closed.
UPDATE organizations SET state = $2, state_changed_at = $3, kept_until = $4 WHERE id = $1;

-- name: GetOwner :one
-- The organization's first owner: who its emails are for.
SELECT user_id, email FROM members
WHERE tenant_id = $1 AND role = 'owner' AND user_id IS NOT NULL
ORDER BY created_at LIMIT 1;

-- name: AddMove :exec
INSERT INTO organization_moves (tenant_id, from_state, to_state, reason, at)
VALUES ($1, $2, $3, $4, $5);

-- name: ListMoves :many
SELECT * FROM organization_moves WHERE tenant_id = $1 ORDER BY id;

-- name: AddWorkflowStart :exec
INSERT INTO workflow_starts (organization_id, workflow, reason, trace) VALUES ($1, $2, $3, $4);

-- name: ClaimWorkflowStarts :many
-- The starts that are due, for one starter at a time: a row another copy
-- holds is skipped, not waited for.
SELECT * FROM workflow_starts WHERE due_at <= now()
ORDER BY due_at LIMIT $1 FOR UPDATE SKIP LOCKED;

-- name: DeleteWorkflowStart :exec
DELETE FROM workflow_starts WHERE id = $1;

-- name: RetryWorkflowStart :exec
UPDATE workflow_starts SET due_at = $2, attempts = attempts + 1, error = $3 WHERE id = $1;

-- name: EndSessionsIn :exec
-- Everybody signed in to the organization is signed out.
DELETE FROM sessions WHERE organization_id = $1;

-- name: ListMyOrganizations :many
-- Every organization the person is in, read as that person.
SELECT o.id, o.name, o.slug, o.state, o.state_changed_at, o.kept_until, m.role
FROM memberships m JOIN organizations o ON o.id = m.tenant_id
WHERE m.user_id = $1
ORDER BY o.name;
