#!/bin/sh
# How many monitors had a failed check, and from when to when.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT count(DISTINCT monitor_id) AS monitors, min(started_at)::time(0) AS first_failed,
    max(started_at)::time(0) AS last_failed, max(started_at) - min(started_at) AS lasted
FROM check_results WHERE NOT up"
