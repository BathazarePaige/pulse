#!/bin/sh
# Thirty six more monitors for every organization in the fleet, every thirty
# seconds: about fifteen hundred monitors, and fifty checks a second.
docker compose exec -T postgres psql -q -U pulse -d monitor <<'SQL'
WITH m AS (
    INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
    SELECT tenant_id, split_part(name, ' ', 1) || ' page ' || n, 'http://127.0.0.1:9900/ok', 30, 10
    FROM monitors CROSS JOIN generate_series(1, 36) AS n
    WHERE name LIKE '% home'
    RETURNING id, tenant_id
)
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT id, tenant_id, interval '30 seconds', now() + random() * interval '30 seconds' FROM m;
SELECT count(*) AS monitors, round(sum(1.0 / interval_seconds)) AS checks_a_second FROM monitors;
SQL
