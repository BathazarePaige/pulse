#!/bin/sh
# The last thirty seconds of writes into usage_events: how many inserts, how
# long each one took, the parts they made, and the parts there are right now.
sh api/ch.sh --multiquery <<'SQL'
SYSTEM FLUSH LOGS;
SELECT
    (SELECT count() FROM system.query_log WHERE type = 'QueryFinish' AND query_kind = 'Insert'
        AND user = 'metering' AND event_time > now() - 30) AS inserts,
    (SELECT round(avg(query_duration_ms)) FROM system.query_log WHERE type = 'QueryFinish'
        AND query_kind = 'Insert' AND user = 'metering' AND event_time > now() - 30) AS ms_each,
    (SELECT count() FROM system.part_log WHERE table = 'usage_events' AND event_type = 'NewPart'
        AND event_time > now() - 30) AS parts_made,
    (SELECT count() FROM system.parts WHERE table = 'usage_events' AND active) AS parts_now;
SQL
