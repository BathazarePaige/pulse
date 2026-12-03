#!/bin/sh
# Swaps the sealed secrets of the webhook endpoints $1 and $2, the way
# somebody who can write to notify's database could. Run it again to swap
# them back.
docker compose exec -T postgres psql -q -U pulse -d notify -c "
UPDATE webhook_endpoints e SET secret_sealed = o.secret_sealed
FROM webhook_endpoints o WHERE (e.id, o.id) IN (('$1', '$2'), ('$2', '$1'))"
echo "swapped the sealed secrets of two endpoints"
