-- name: LockMonitor :one
-- The row stays locked until the transaction ends. Two checks of one monitor
-- take turns.
SELECT * FROM monitors WHERE tenant_id = $1 AND id = $2 FOR UPDATE;

-- name: AddCheckResult :one
-- A turn that has a result already adds nothing, and returns no row.
INSERT INTO check_results (tenant_id, monitor_id, due_at, started_at, up, status_code, error,
    remote_address, dns_us, connect_us, tls_us, first_byte_us, total_us, method)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14)
ON CONFLICT (tenant_id, monitor_id, due_at) DO NOTHING
RETURNING *;

-- name: SetMonitorStatus :exec
UPDATE monitors SET status = $3, checked_at = $4, failures = $5, failing_since = $6
WHERE tenant_id = $1 AND id = $2;

-- name: ListCheckResults :many
-- A page of checks, newest first: the ones before the last of the page before.
SELECT * FROM check_results
WHERE tenant_id = $1 AND monitor_id = $2 AND id < sqlc.arg(before)
ORDER BY id DESC
LIMIT $3;

-- name: SkipTurn :exec
-- A turn we didn't check, and why. A turn that has a row already gets no second one.
INSERT INTO check_results (tenant_id, monitor_id, due_at, started_at, up, error, skipped)
VALUES ($1, $2, $3, now(), false, $4, true)
ON CONFLICT (tenant_id, monitor_id, due_at) DO NOTHING;
