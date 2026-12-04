#!/bin/sh
# The same four questions as questions.sh, asked of ClickHouse as analytics,
# for the organization with the ID $1: from every check, or, with $2 =
# rollups, from the hourly and daily states. Prints each answer and how long
# ClickHouse took.
ask() {
    echo "$1"
    docker compose exec -T clickhouse clickhouse-client -u analytics --password analytics -d analytics \
        --time -q "$2 SETTINGS SQL_tenant_id = '$org'" 2>&1 | sed 's/^\([0-9.]*\)$/Time: \1 s/'
}
org=$1
shop="(SELECT monitor_id FROM checks_daily GROUP BY monitor_id ORDER BY sum(checks) DESC LIMIT 1)"
if [ "$2" = rollups ]; then
    ask "1. Uptime of the shop, last month and last quarter" "
        SELECT round(100 * sumIf(up_checks, day > today() - 30) / sumIf(checks, day > today() - 30), 3),
            round(100 * sum(up_checks) / sum(checks), 3)
        FROM checks_daily WHERE monitor_id = $shop AND day > today() - 90"
    ask "2. Median and p95 of the shop, every day of the last month" "
        SELECT count() || ' days' FROM (SELECT day, quantilesDDMerge(0.01, 0.5, 0.95, 0.99)(latency)
        FROM checks_daily WHERE monitor_id = $shop AND day > today() - 30 GROUP BY day)"
    ask "3. Every monitor, last quarter: uptime and p95" "
        SELECT count() || ' monitors' FROM (SELECT monitor_id, sum(up_checks) / sum(checks),
            quantilesDDMerge(0.01, 0.5, 0.95, 0.99)(latency)
        FROM checks_daily WHERE day > today() - 90 GROUP BY monitor_id)"
    ask "4. A status page: ninety days of uptime, a bar a day, for every monitor" "
        SELECT count() || ' bars' FROM (SELECT monitor_id, day, sum(up_checks) / sum(checks)
        FROM checks_daily WHERE day > today() - 90 GROUP BY monitor_id, day)"
else
    ask "1. Uptime of the shop, last month and last quarter" "
        SELECT round(100 * avgIf(up, started_at > now() - INTERVAL 30 DAY), 3), round(100 * avg(up), 3)
        FROM check_results WHERE monitor_id = $shop AND started_at > now() - INTERVAL 90 DAY"
    ask "2. Median and p95 of the shop, every day of the last month" "
        SELECT count() || ' days' FROM (SELECT toDate(started_at) AS day, quantilesExact(0.5, 0.95)(total_us)
        FROM check_results WHERE monitor_id = $shop AND up AND started_at > now() - INTERVAL 30 DAY
        GROUP BY day)"
    ask "3. Every monitor, last quarter: uptime and p95" "
        SELECT count() || ' monitors' FROM (SELECT monitor_id, avg(up), quantileExactIf(0.95)(total_us, up)
        FROM check_results WHERE started_at > now() - INTERVAL 90 DAY GROUP BY monitor_id)"
    ask "4. A status page: ninety days of uptime, a bar a day, for every monitor" "
        SELECT count() || ' bars' FROM (SELECT monitor_id, toDate(started_at) AS day, avg(up)
        FROM check_results WHERE started_at > now() - INTERVAL 90 DAY GROUP BY monitor_id, day)"
fi
