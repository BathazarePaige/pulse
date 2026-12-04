#!/bin/sh
# A year of checks for the monitor with the ID $1, one every $2 seconds (30 by
# default), written straight into monitor's database, with a year's life in
# it: busier afternoons, a slow hour now and then, a few outages, and two slow
# hours six days ago. Each ID is a UUIDv7 made for the moment its check
# started, so they sort by time, and each check was due when it started.
every=${2:-30}
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
INSERT INTO check_results (id, tenant_id, monitor_id, started_at, due_at, up, status_code, total_us)
SELECT uuidv7(-(n * interval '$every seconds')), tenant_id, id, at, at,
    NOT down, CASE WHEN down THEN 503 ELSE 200 END,
    CASE WHEN down THEN 10000000
        ELSE (busy * slow * exp(0.35 * (random() + random() + random() - 1.5)))::int END
FROM monitors,
    generate_series(1, (365 * 86400 / $every)::int) AS n,
    LATERAL (SELECT now() - n * interval '$every seconds' AS at) t,
    LATERAL (SELECT date_trunc('hour', at) AS hour) h,
    LATERAL (SELECT
        45000 + 25000 * greatest(0, sin(pi() * (extract(hour FROM at) - 8) / 12)) AS busy,
        CASE WHEN hashtext(id::text || hour::text) % 250 = 0
            OR (hour::date = current_date - 6 AND extract(hour FROM hour) IN (14, 15))
            THEN 30 ELSE 1 END AS slow,
        hashtext(id::text || hour::text || 'down') % 600 = 0 AND extract(minute FROM at) < 25 AS down) f
WHERE id = '$1';
ANALYZE check_results;
SELECT count(*) AS checks FROM check_results WHERE monitor_id = '$1';
SQL
