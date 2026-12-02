#!/bin/sh
# Every monitor on the schedule, by how many results it has for the turns that
# were due between 100 and 40 seconds ago. That's one minute: two turns each.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT results, count(*) AS monitors FROM (
    SELECT s.monitor_id, count(c.id) AS results
    FROM schedule s LEFT JOIN check_results c ON c.monitor_id = s.monitor_id
        AND c.due_at >= now() - interval '100 seconds' AND c.due_at < now() - interval '40 seconds'
    GROUP BY s.monitor_id
) AS turns GROUP BY results"
