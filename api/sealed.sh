#!/bin/sh
# Which data key sealed the webhook secrets of the organization $1: the
# version in each value's prefix, and how many values have it.
docker compose exec -T postgres psql -U pulse -d notify -c "
SELECT split_part(secret_sealed, ':', 2) AS data_key, count(*) AS secrets
FROM webhook_endpoints WHERE tenant_id = '$1' GROUP BY 1 ORDER BY 1"
