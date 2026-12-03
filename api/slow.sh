#!/bin/sh
# Signs everybody out of Acme, the way closing it does, inside a transaction
# that's rolled back, and shows the plan and how long it took.
docker compose exec -T postgres psql -U pulse -d identity <<'SQL' | grep -E 'on sessions|Removed|Execution'
BEGIN;
EXPLAIN (ANALYZE, COSTS OFF)
DELETE FROM sessions WHERE organization_id = (SELECT id FROM organizations WHERE slug = 'acme');
ROLLBACK;
SQL
