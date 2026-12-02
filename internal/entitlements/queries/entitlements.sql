-- name: SaveSubscription :execrows
-- Billing's word on an organization's subscription, unless we've heard a
-- newer one: events can arrive out of order. No row for an old word.
INSERT INTO subscriptions (tenant_id, plan_id, status, changed_at) VALUES ($1, $2, $3, $4)
ON CONFLICT (tenant_id) DO UPDATE SET plan_id = $2, status = $3, changed_at = $4
WHERE subscriptions.changed_at < $4;

-- name: Resolve :many
-- Every key, and what the organization gets for it right now: an override
-- that hasn't expired, or else its plan's grant. Without a live
-- subscription, its plan is none.
WITH plan AS (
    SELECT coalesce(
        (SELECT plan_id FROM subscriptions WHERE tenant_id = $1 AND status <> 'canceled'), 'none'
    )::text AS id
)
SELECT plan.id AS plan_id, f.key, f.kind, coalesce(o.value, g.value) AS value, o.expires_at
FROM plan
JOIN grants g ON g.plan_id = plan.id
JOIN features f ON f.key = g.key
LEFT JOIN overrides o ON o.tenant_id = $1 AND o.key = f.key AND o.expires_at > now()
ORDER BY f.key;

-- name: SetOverride :execrows
-- Staff give the organization a value of its own for a key, in place of any
-- it had. A key that doesn't exist, or that nobody may override, sets nothing.
INSERT INTO overrides (tenant_id, key, value, reason, granted_by, expires_at)
SELECT $1, f.key, $3, $4, $5, $6 FROM features f WHERE f.key = $2 AND f.overridable
ON CONFLICT (tenant_id, key) DO UPDATE
SET value = $3, reason = $4, granted_by = $5, expires_at = $6, created_at = now();
