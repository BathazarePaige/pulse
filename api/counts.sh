#!/bin/sh
# Every check made before today, counted where it's kept: monitor's Postgres,
# and analytics' table and both its rollups. Today's are still arriving.
docker compose exec -T postgres psql -U pulse -d monitor -tAc "
    SELECT 'postgres        ' || count(*) FROM check_results WHERE started_at < current_date"
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
    SELECT 'clickhouse      ' || toString(count()) FROM check_results WHERE started_at < today();
    SELECT 'checks_hourly   ' || toString(sum(checks)) FROM checks_hourly WHERE hour < today();
    SELECT 'checks_daily    ' || toString(sum(checks)) FROM checks_daily WHERE day < today()"
