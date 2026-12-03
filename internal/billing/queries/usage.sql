-- name: MeterPrice :one
-- What usage of meter over the allowance costs on a plan, if anything.
SELECT * FROM meter_prices WHERE plan_id = $1 AND meter = $2 AND currency = $3 AND active;

-- name: AddStatement :execrows
-- A statement we haven't had before. One we've had adds no row.
INSERT INTO usage_statements (tenant_id, meter, period_start, period_end, used, included, amount, currency)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (tenant_id, meter, period_start) DO NOTHING;
