#!/bin/sh
# How Postgres answers the third question for the organization with the ID
# $1: the plan it ran, and how many rows it read to get there.
plan() {
    docker compose exec -T postgres psql -q -U monitor_app -d monitor
}
plan <<SQL | grep -E 'Scan|rows=|Removed|Execution' | cut -c1-110
SET app.tenant_id = '$1';
EXPLAIN (ANALYZE, BUFFERS, COSTS OFF, TIMING OFF)
SELECT monitor_id, avg(up::int), percentile_cont(0.95) WITHIN GROUP (ORDER BY total_us)
FROM check_results WHERE started_at > now() - interval '90 days'
GROUP BY 1;
SQL
