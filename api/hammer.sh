#!/bin/sh
# A server whose merges can't keep up, played on a laptop: a copy of the usage
# table with its merges stopped, and one-row inserts from thirty two
# connections at once. It prints the inserts a second, and how it ended.
sh api/ch.sh --multiquery <<'SQL'
DROP TABLE IF EXISTS usage_hammered;
CREATE TABLE usage_hammered AS usage_events;
SYSTEM STOP MERGES usage_hammered;
SQL
row="(generateUUIDv7(), 'checks', now(), generateUUIDv7(), 1)"
echo "INSERT INTO pulse.usage_hammered (tenant_id, meter, at, id, quantity) VALUES $row" |
    docker compose exec -T clickhouse clickhouse-benchmark -u pulse --password pulse \
        --concurrency 32 --iterations 5000 --async_insert 0 2>&1 |
    grep -oE 'QPS: [0-9]+|Too many parts \([0-9]+ [^)]*\)' |
    awk '/QPS/ { printf "%s%s", $2, (++n % 15 ? " " : "\n"); next } { print "\n" $0 }'
sh api/ch.sh -q "DROP TABLE usage_hammered"
