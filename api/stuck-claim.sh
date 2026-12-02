#!/bin/sh
# A scheduler that freezes halfway through its claim, played by psql. It claims
# the turns of the next few seconds and moves them on. Then it waits for input
# that never comes, with its transaction open, and never commits.
docker compose exec postgres psql -U monitor_app -d monitor -c "BEGIN" -c "
UPDATE schedule SET due_at = due_at + every WHERE monitor_id IN (
    SELECT monitor_id FROM schedule WHERE due_at <= now() + interval '3 seconds'
    ORDER BY due_at LIMIT 100 FOR UPDATE SKIP LOCKED)" -f -
