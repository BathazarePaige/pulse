#!/bin/sh
# The organizations whose checks of the last 30 seconds asked with HEAD.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT split_part(m.name, ' ', 1) AS organization, string_agg(DISTINCT c.method, ', ') AS asked
FROM check_results c JOIN monitors m ON m.id = c.monitor_id
WHERE c.started_at > now() - interval '30 seconds' AND c.method <> 'GET'
GROUP BY 1 ORDER BY 1"
