#!/bin/sh
# How one batch finds its rows in notify's inbox, on a day when nothing is
# old enough to go: what the job does every hour, most hours.
docker compose exec -T postgres psql -U pulse -d notify <<'SQL' | grep -E 'Scan|Rows Removed|Execution'
EXPLAIN (ANALYZE, COSTS OFF)
SELECT ctid FROM inbox WHERE created_at < now() - interval '400 days' LIMIT 1000;
SQL
