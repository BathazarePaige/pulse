-- name: GetCustomer :one
SELECT * FROM customers WHERE tenant_id = $1;

-- name: OpenCustomer :exec
-- The customer the provider opened for a new organization, before any card.
-- One that's there already stays.
INSERT INTO customers (tenant_id, customer_id) VALUES ($1, $2)
ON CONFLICT (tenant_id) DO NOTHING;

-- name: SaveCustomer :exec
INSERT INTO customers (tenant_id, customer_id, method_id) VALUES ($1, $2, $3)
ON CONFLICT (tenant_id) DO UPDATE SET customer_id = $2, method_id = $3, updated_at = now();

-- name: RecordProviderEvent :execrows
-- Nothing comes back for an event we've had before.
INSERT INTO provider_events (event_id) VALUES ($1) ON CONFLICT DO NOTHING;
