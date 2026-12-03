#!/bin/sh
# Gives the organization with the ID $1 monitors of its own: $2 of them on the
# target, every thirty seconds, written straight into monitor's database.
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
WITH m AS (
    INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
    SELECT '$1', 'site ' || n, 'http://127.0.0.1:9900/ok', 30, 10 FROM generate_series(1, $2) AS n
    RETURNING id, tenant_id
)
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT id, tenant_id, interval '30 seconds', now() + random() * interval '30 seconds' FROM m;
SQL
