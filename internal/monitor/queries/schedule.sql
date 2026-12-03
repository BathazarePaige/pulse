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
-- The turns that are due, taken fairly: every tenant's oldest turn first, then
-- every tenant's second, and so on, up to a limit. SKIP LOCKED leaves the rows
-- that another scheduler is claiming right now to that one. Each due time
-- moves on to the first turn after now: that's the lease.
WITH busy AS (
    -- Each tenant's turns in flight. One that's been out for two minutes has
    -- no result coming, and stops counting.
    SELECT tenant_id, count(*) AS turns FROM schedule
    WHERE claimed_at > now() - interval '2 minutes'
    GROUP BY tenant_id
), ranked AS (
    -- A due turn's place in its own tenant's line, behind the turns in flight.
    SELECT monitor_id,
        coalesce(busy.turns, 0) + row_number() OVER (PARTITION BY tenant_id ORDER BY due_at) AS place
    FROM schedule LEFT JOIN busy USING (tenant_id)
    WHERE due_at <= now()
), due AS (
    SELECT s.monitor_id, s.due_at FROM schedule s JOIN ranked USING (monitor_id)
    LEFT JOIN allowances a ON a.tenant_id = s.tenant_id
    WHERE s.due_at <= now() AND ranked.place <= coalesce(a.checks_in_flight, @in_flight::integer)
    ORDER BY ranked.place, s.due_at
    LIMIT @max
    FOR UPDATE OF s SKIP LOCKED
)
UPDATE schedule s
SET due_at = date_bin(s.every, now(), due.due_at) + s.every,
    claimed_turn = due.due_at, claimed_at = now()
FROM due
WHERE s.monitor_id = due.monitor_id
RETURNING s.monitor_id, s.tenant_id, due.due_at;

-- name: TurnDone :exec
-- A turn has its result, so it's no longer in flight.
UPDATE schedule SET claimed_turn = NULL, claimed_at = NULL
WHERE monitor_id = $1 AND claimed_turn = $2;

-- name: SetStanding :execrows
-- Billing's word on a tenant, unless we've heard a newer one: events can
-- arrive out of order. No row comes back for an old word.
INSERT INTO standings (tenant_id, suspended, changed_at) VALUES ($1, $2, $3)
ON CONFLICT (tenant_id) DO UPDATE SET suspended = $2, changed_at = $3
WHERE standings.changed_at < $3;

-- name: UnscheduleAll :exec
-- Every monitor of the tenant comes off the schedule. The monitors stay.
DELETE FROM schedule WHERE tenant_id = $1;

-- name: ScheduleAll :exec
-- Every monitor of the tenant that isn't paused goes back on the schedule,
-- first due at a random moment of its interval. Not while the tenant is
-- suspended, or closed.
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT m.id, m.tenant_id, every, now() + random() * every
FROM monitors m, make_interval(secs => m.interval_seconds) AS every
WHERE m.tenant_id = $1 AND NOT m.paused AND NOT EXISTS (
    SELECT 1 FROM standings s WHERE s.tenant_id = m.tenant_id AND (s.suspended OR s.closed))
ON CONFLICT (monitor_id) DO NOTHING;

-- name: SetClosed :exec
-- Whether the tenant is closed. Any word from billing is newer than none.
INSERT INTO standings (tenant_id, suspended, changed_at, closed) VALUES ($1, false, '-infinity', $2)
ON CONFLICT (tenant_id) DO UPDATE SET closed = $2;

-- name: SetAllowance :exec
-- How many checks a tenant may have in flight, unless we've heard a newer
-- word: events can arrive out of order.
INSERT INTO allowances (tenant_id, checks_in_flight, changed_at) VALUES ($1, $2, $3)
ON CONFLICT (tenant_id) DO UPDATE SET checks_in_flight = $2, changed_at = $3
WHERE allowances.changed_at < $3;
