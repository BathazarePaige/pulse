-- name: Schedule :exec
-- Puts a monitor on the schedule, first due at a random moment of its first
-- interval. A monitor that's on it already gets the new interval, and a
-- shorter one counts from now.
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT @monitor_id, @tenant_id, every, now() + random() * every
FROM make_interval(secs => @interval_seconds::integer) AS every
ON CONFLICT (monitor_id) DO UPDATE
SET every = excluded.every, due_at = least(schedule.due_at, excluded.due_at);

-- name: Unschedule :exec
DELETE FROM schedule WHERE tenant_id = $1 AND monitor_id = $2;

-- name: ClaimDue :many
-- The monitors whose turn has come, oldest first, up to a limit. SKIP LOCKED
-- leaves the rows that another scheduler is claiming right now to that one.
-- Each due time moves on to the first turn after now: that's the lease.
WITH due AS (
    SELECT monitor_id, due_at FROM schedule
    WHERE due_at <= now()
    ORDER BY due_at
    LIMIT $1
    FOR UPDATE SKIP LOCKED
)
UPDATE schedule s
SET due_at = date_bin(s.every, now(), due.due_at) + s.every
FROM due
WHERE s.monitor_id = due.monitor_id
RETURNING s.monitor_id, s.tenant_id, due.due_at;
