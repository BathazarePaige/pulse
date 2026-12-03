#!/bin/sh
# Every monitor that's down right now, with what its latest check found.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT m.name, c.status_code AS status, c.error
FROM monitors m
CROSS JOIN LATERAL (
    SELECT * FROM check_results WHERE monitor_id = m.id ORDER BY id DESC LIMIT 1
) c
WHERE m.status = 'down' ORDER BY m.name"
