#!/bin/sh
# Every monitor, with its checks of the last minute, and whether it's on the
# schedule. As the superuser, so we see every tenant at once.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT m.name, count(c.id) AS last_minute, s.monitor_id IS NOT NULL AS scheduled
FROM monitors m
LEFT JOIN check_results c ON c.monitor_id = m.id AND c.started_at > now() - interval '1 minute'
LEFT JOIN schedule s ON s.monitor_id = m.id
GROUP BY m.name, s.monitor_id
ORDER BY m.name"
