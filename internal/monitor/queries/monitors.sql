-- name: CreateMonitor :one
INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds, expected_status)
VALUES ($1, $2, $3, $4, $5, $6)
RETURNING *;

-- name: GetMonitor :one
SELECT * FROM monitors WHERE tenant_id = $1 AND id = $2;

-- name: ListMonitors :many
SELECT * FROM monitors WHERE tenant_id = $1 ORDER BY id;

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
