#!/bin/sh
# ClickHouse's own client, inside its container, as pulse: the user that owns
# the tables. Any arguments go to the client.
exec docker compose exec -T clickhouse \
    clickhouse-client -u pulse --password pulse -d pulse --format PrettyCompactMonoBlock "$@"
