#!/bin/sh
# One question four ways: daily usage for the last thirty days, for one
# organization and for all of them, from every event and from the hourly
# totals. Then what each one read, and how long it took.
sh api/ch.sh --multiquery <<'SQL' >/dev/null
SET use_query_cache = 0;
SELECT meter, toDate(at) AS day, sum(quantity) FROM usage_events
WHERE tenant_id = '00000000-0000-4000-8000-000000000042' AND at >= now() - INTERVAL 30 DAY
GROUP BY meter, day SETTINGS log_comment = 'events, one organization';
SELECT meter, toDate(hour) AS day, sum(quantity) FROM usage_hourly
WHERE tenant_id = '00000000-0000-4000-8000-000000000042' AND hour >= now() - INTERVAL 30 DAY
GROUP BY meter, day SETTINGS log_comment = 'hourly, one organization';
SELECT tenant_id, meter, toDate(at) AS day, sum(quantity) FROM usage_events
WHERE at >= now() - INTERVAL 30 DAY
GROUP BY tenant_id, meter, day SETTINGS log_comment = 'events, everybody';
SELECT tenant_id, meter, toDate(hour) AS day, sum(quantity) FROM usage_hourly
WHERE hour >= now() - INTERVAL 30 DAY
GROUP BY tenant_id, meter, day SETTINGS log_comment = 'hourly, everybody';
SYSTEM FLUSH LOGS;
SQL
sh api/ch.sh -q "
SELECT log_comment AS question, formatReadableQuantity(read_rows) AS rows_read,
    formatReadableSize(read_bytes) AS bytes_read, query_duration_ms AS ms
FROM system.query_log
WHERE type = 'QueryFinish' AND log_comment LIKE '%, %' AND event_time > now() - 60
ORDER BY event_time_microseconds"
