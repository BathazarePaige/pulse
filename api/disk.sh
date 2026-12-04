#!/bin/sh
# The same checks on disk: monitor's table in Postgres, with its indexes, and
# analytics' table and both rollups in ClickHouse, compressed. Each with the
# rows it holds.
docker compose exec -T postgres psql -U pulse -d monitor -tAc "
    SELECT format('%-16s %9s rows  %s', 'postgres', count(*),
        pg_size_pretty(pg_total_relation_size('check_results')))
    FROM check_results"
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
    SELECT format('{} {} rows  {}', rpad(table, 16), leftPad(toString(sum(rows)), 9),
        formatReadableSize(sum(bytes_on_disk)))
    FROM system.parts WHERE database = 'analytics' AND table LIKE 'check%' AND active
    GROUP BY table ORDER BY sum(rows) DESC"
