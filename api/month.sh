#!/bin/sh
# A month of history: a check every thirty seconds for every monitor, for the
# last thirty days, written straight into monitor's database as the superuser.
docker compose exec -T postgres psql -q -U pulse -d monitor <<'SQL'
INSERT INTO check_results (tenant_id, monitor_id, started_at, up, status_code, total_us)
SELECT m.tenant_id, m.id, at, true, 200, 20000 + (random() * 30000)::int
FROM monitors m
CROSS JOIN generate_series(now() - interval '30 days', now(), interval '30 seconds') AS at;
SELECT count(*) AS check_results, pg_size_pretty(pg_total_relation_size('check_results')) AS size
FROM check_results;
SQL
