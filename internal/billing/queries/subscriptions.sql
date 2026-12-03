-- name: StartTrial :execrows
-- A new organization's first subscription. An organization that has one
-- already gets nothing new.
INSERT INTO subscriptions (tenant_id, price_id, status, current_period_start, current_period_end, trial_end)
VALUES ($1, $2, 'trialing', $3, $4, $4)
ON CONFLICT (tenant_id) WHERE status <> 'canceled' DO NOTHING;

-- name: GetSubscription :one
-- The organization's latest subscription.
SELECT * FROM subscriptions WHERE tenant_id = $1 ORDER BY id DESC LIMIT 1;

-- name: LockSubscription :one
-- The same, locked until the transaction ends, so two changes take turns.
SELECT * FROM subscriptions WHERE tenant_id = $1 ORDER BY id DESC LIMIT 1 FOR UPDATE;

-- name: SaveSubscription :one
UPDATE subscriptions
SET price_id = $3, status = $4, current_period_start = $5, current_period_end = $6, trial_end = $7,
    cancel_at_period_end = $8, next_price_id = $9, suspended_at = $10, updated_at = now()
WHERE tenant_id = $1 AND id = $2
RETURNING *;

-- name: AddCharge :exec
INSERT INTO pending_charges (tenant_id, subscription_id, description, amount, currency)
VALUES ($1, $2, $3, $4, $5);

-- name: MarkTrialReminded :one
-- The trial, marked as reminded. Nothing comes back when it was reminded
-- already, or isn't a trial any more.
UPDATE subscriptions SET trial_reminded_at = sqlc.arg(at)
WHERE tenant_id = $1 AND status = 'trialing' AND trial_reminded_at IS NULL
RETURNING *;

-- name: ResumeSubscription :execrows
-- A subscription that picks up where a closed one stopped. An organization
-- that has a live one already gets nothing new.
INSERT INTO subscriptions (tenant_id, price_id, status, current_period_start, current_period_end, trial_end)
VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (tenant_id) WHERE status <> 'canceled' DO NOTHING;
