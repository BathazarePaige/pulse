-- name: CreateMonitor :one
INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds, expected_status)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetMonitor :one
SELECT * FROM monitors WHERE tenant_id = $1 AND id = $2;

-- name: ListMonitors :many
-- A page of monitors, oldest first: the ones after the last of the page before.
SELECT * FROM monitors
WHERE tenant_id = $1 AND id > sqlc.arg(after)
ORDER BY id
LIMIT $2;

-- name: UpdateMonitor :one
UPDATE monitors
SET name = $3, url = $4, interval_seconds = $5, timeout_seconds = $6, expected_status = $7
WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: SetMonitorPaused :one
UPDATE monitors SET paused = $3 WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: DeleteMonitor :execrows
DELETE FROM monitors WHERE tenant_id = $1 AND id = $2;

-- name: LockMonitors :exec
-- Takes the tenant's lock on its monitors until the transaction ends. It's a
-- lock on a number, not on a row, so it works before there's a row to lock.
SELECT pg_advisory_xact_lock(hashtextextended('monitors/' || @tenant_id::uuid, 0));

-- name: CountMonitors :one
SELECT count(*) FROM monitors WHERE tenant_id = $1;
