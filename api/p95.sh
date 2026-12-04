#!/bin/sh
# The shop's p95 for one day, $2 days ago, for the organization with the ID
# $1, worked out three ways: the average of each hour's p95, the exact p95 of
# every check that day, and the p95 read from the hourly states, merged.
docker compose exec -T clickhouse clickhouse-client -u analytics --password analytics -d analytics -q "
WITH (SELECT monitor_id FROM checks_daily GROUP BY monitor_id ORDER BY sum(checks) DESC LIMIT 1) AS shop,
    today() - $2 AS day
SELECT
    (SELECT round(avg(p95) / 1000) FROM (
        SELECT quantileExact(0.95)(total_us) AS p95 FROM check_results
        WHERE monitor_id = shop AND toDate(started_at) = day AND up GROUP BY toStartOfHour(started_at)))
        AS \"average of hourly p95s, ms\",
    (SELECT round(quantileExact(0.95)(total_us) / 1000) FROM check_results
        WHERE monitor_id = shop AND toDate(started_at) = day AND up) AS \"exact p95 of the day, ms\",
    (SELECT round(quantilesDDMerge(0.01, 0.5, 0.95, 0.99)(latency)[2] / 1000) FROM checks_hourly
        WHERE monitor_id = shop AND toDate(hour) = day) AS \"p95 from merged states, ms\"
SETTINGS SQL_tenant_id = '$1'
FORMAT Vertical" | tail -n +3
