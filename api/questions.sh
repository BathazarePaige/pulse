#!/bin/sh
# The questions every customer asks on day one, answered by monitor's
# Postgres the way the service would: as monitor_app, with the tenant set to
# the organization with the ID $1. Prints each answer's size and how long it
# took.
docker compose exec -T postgres psql -q -U monitor_app -d monitor <<SQL | grep -vE '^(-|$)'
SET app.tenant_id = '$1';
\pset footer off
\pset tuples_only on
\timing on
\echo 1. Uptime of the shop, last month and last quarter
SELECT round(100 * avg(up::int) FILTER (WHERE started_at > now() - interval '30 days'), 3) AS month,
    round(100 * avg(up::int), 3) AS quarter
FROM check_results r JOIN monitors m ON m.id = r.monitor_id
WHERE m.name = 'Shop' AND started_at > now() - interval '90 days';
\echo 2. Median and p95 of the shop, every day of the last month
SELECT count(*) || ' days' FROM (
    SELECT started_at::date, percentile_cont(array[0.5, 0.95]) WITHIN GROUP (ORDER BY total_us)
    FROM check_results r JOIN monitors m ON m.id = r.monitor_id
    WHERE m.name = 'Shop' AND up AND started_at > now() - interval '30 days'
    GROUP BY 1) d;
\echo 3. Every monitor, last quarter: uptime and p95
SELECT count(*) || ' monitors' FROM (
    SELECT monitor_id, avg(up::int), percentile_cont(0.95) WITHIN GROUP (ORDER BY total_us)
    FROM check_results WHERE started_at > now() - interval '90 days'
    GROUP BY 1) m;
\echo 4. A status page: ninety days of uptime, a bar a day, for every monitor
SELECT count(*) || ' bars' FROM (
    SELECT monitor_id, started_at::date, avg(up::int)
    FROM check_results WHERE started_at > now() - interval '90 days'
    GROUP BY 1, 2) b;
SQL
