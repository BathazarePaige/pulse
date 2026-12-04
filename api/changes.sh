#!/bin/sh
# Every subscription change analytics has kept today, oldest first: what
# billing said, and what analytics worked out it's worth a month.
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
    SELECT formatDateTime(at, '%H:%i:%S') AS time, right(toString(tenant_id), 8) AS customer, kind,
        status, plan_id AS plan, every, amount / 100 AS price, mrr / 100 AS a_month
    FROM subscription_changes WHERE at >= today() ORDER BY at, event_id
    FORMAT PrettyCompactMonoBlock"
