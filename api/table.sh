#!/bin/sh
# check_results in monitor's Postgres: its rows, its size on disk with its
# indexes and every partition, and how many partitions it has.
docker compose exec -T postgres psql -U pulse -d monitor -tA <<'SQL'
SELECT format('%s rows, %s on disk, %s partitions', count(*),
    pg_size_pretty(coalesce((SELECT sum(pg_total_relation_size(inhrelid)) FROM pg_inherits
        WHERE inhparent = 'check_results'::regclass), 0) + pg_total_relation_size('check_results')),
    (SELECT count(*) FROM pg_inherits WHERE inhparent = 'check_results'::regclass))
FROM check_results;
SQL
