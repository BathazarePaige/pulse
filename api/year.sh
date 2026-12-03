#!/bin/sh
# A year of checks for the monitor with the ID $1: one every thirty seconds,
# a million of them, written straight into monitor's database. Each ID is a
# UUIDv7 made for the moment its check started, so they sort by time.
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
INSERT INTO check_results (id, tenant_id, monitor_id, started_at, up, status_code, total_us)
SELECT uuidv7(-(n * interval '30 seconds')), tenant_id, id, now() - n * interval '30 seconds',
    true, 200, 40000 + (random() * 20000)::int
FROM monitors, generate_series(1, 1000000) AS n
WHERE id = '$1';
ANALYZE check_results;
SELECT count(*) AS checks FROM check_results WHERE monitor_id = '$1';
SQL
