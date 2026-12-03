#!/bin/sh
# Every move the organization with the slug $1 has made, oldest first.
docker compose exec -T postgres psql -U pulse -d identity -c "
SELECT m.from_state AS from, m.to_state AS to, m.reason, to_char(m.at, 'HH24:MI:SS') AS at
FROM organization_moves m JOIN organizations o ON o.id = m.tenant_id
WHERE o.slug = '$1' ORDER BY m.id"
