-- name: LockMonitor :one
-- The row stays locked until the transaction ends. Two checks of one monitor
-- take turns.
SELECT * FROM monitors WHERE tenant_id = $1 AND id = $2 FOR UPDATE;

-- name: AddCheckResult :one
INSERT INTO check_results (tenant_id, monitor_id, started_at, up, status_code, error,
    remote_address, dns_us, connect_us, tls_us, first_byte_us, total_us)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12)
RETURNING *;

-- name: SetMonitorStatus :exec
UPDATE monitors SET status = $3, checked_at = $4 WHERE tenant_id = $1 AND id = $2;

-- name: ListCheckResults :many
SELECT * FROM check_results
WHERE tenant_id = $1 AND monitor_id = $2
ORDER BY id DESC
LIMIT $3;
