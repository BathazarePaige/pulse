#!/bin/sh
# Adds a monitor called "$1 $2" for the made-up organization $1, on the
# target's path $3, the way the fleet's monitors were written.
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
WITH m AS (
    INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
    VALUES (md5('demo/$1')::uuid, '$1 $2', 'http://127.0.0.1:9900/$3', 30, 10)
    RETURNING id, tenant_id
)
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT id, tenant_id, interval '30 seconds', now() FROM m;
SQL
