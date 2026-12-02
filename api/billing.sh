#!/bin/sh
# Every subscription and every pending charge, of every tenant. It reads as the
# database's superuser, who only exists on a laptop. The service itself never
# sees more than one tenant's rows.
q() { docker compose exec -T postgres psql -U pulse -d billing -c "$1"; }
q "SELECT right(tenant_id::text, 6) AS tenant, price_id, status, current_period_end::date AS period_end,
    cancel_at_period_end AS cancel, next_price_id AS next FROM subscriptions ORDER BY id"
q "SELECT right(tenant_id::text, 6) AS tenant, description, amount, currency FROM pending_charges ORDER BY id"
