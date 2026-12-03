-- name: SaveAllowance :execrows
-- Entitlements' word on what an organization's plan includes, unless we've
-- heard a newer one. No row for an old word.
INSERT INTO allowances (tenant_id, plan_id, checks_included, checks_overage, changed_at)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (tenant_id) DO UPDATE
SET plan_id = $2, checks_included = $3, checks_overage = $4, changed_at = $5
WHERE allowances.changed_at < $5;

-- name: AllowPeriod :exec
-- The new allowance is the one of the period it was given in.
UPDATE periods p SET plan_id = a.plan_id, checks_included = a.checks_included,
    checks_overage = a.checks_overage
FROM allowances a
WHERE p.tenant_id = @tenant_id AND a.tenant_id = @tenant_id AND p.start_at <= @at AND p.end_at > @at
    AND p.closed_at IS NULL;

-- name: SavePeriod :exec
-- A period billing told us about, with the allowance we know. A period we
-- know takes the newer end: a trial can end early.
INSERT INTO periods (tenant_id, start_at, end_at, plan_id, checks_included, checks_overage, changed_at)
SELECT $1, $2, $3, a.plan_id, a.checks_included, a.checks_overage, $4
FROM (SELECT 1) AS one LEFT JOIN allowances a ON a.tenant_id = $1
ON CONFLICT (tenant_id, start_at) DO UPDATE SET end_at = $3, changed_at = $4
WHERE periods.changed_at < $4 AND periods.closed_at IS NULL;

-- name: ClaimChore :execrows
-- The chore, if it's due, moved on by every: the lease. One copy gets it.
UPDATE chores SET due_at = now() + make_interval(secs => @every_seconds::float8)
WHERE name = @name AND due_at <= now();

-- name: OpenPeriods :many
-- The periods going on right now, whose allowance we know.
SELECT * FROM periods
WHERE start_at <= now() AND end_at > now() AND checks_included IS NOT NULL;

-- name: Alert :execrows
-- The period is told about percent once: a period that was told about it,
-- or about more, isn't told again.
UPDATE periods SET alerted = $3 WHERE tenant_id = $1 AND start_at = $2 AND alerted < $3;

-- name: EndedPeriods :many
-- The periods that ended a while ago, and have no statement yet.
SELECT * FROM periods
WHERE closed_at IS NULL AND end_at <= now() - make_interval(secs => @after_seconds::float8)
    AND checks_included IS NOT NULL
ORDER BY end_at
LIMIT 100;

-- name: ClosePeriod :execrows
-- A period gets its statement once.
UPDATE periods SET closed_at = now() WHERE tenant_id = $1 AND start_at = $2 AND closed_at IS NULL;
