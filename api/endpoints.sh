#!/bin/sh
# The webhook endpoints of the organization with the ID $1, and whether each is off.
docker compose exec -T postgres psql -U pulse -d notify -c "
SELECT url, disabled_at IS NOT NULL AS off, disabled_why AS why
FROM webhook_endpoints WHERE tenant_id = '$1'"
