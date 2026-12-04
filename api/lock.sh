#!/bin/sh
# A maintenance session that takes the monitors table for itself, and holds it
# for $1 seconds: nobody can read a monitor until it lets go.
docker compose exec -T postgres psql -q -t -A -U pulse -d monitor \
    -c "BEGIN" -c "LOCK TABLE monitors" \
    -c "SELECT 'monitors: locked for $1 seconds'" -c "SELECT pg_sleep($1)" -c "COMMIT" 2>/dev/null
echo "monitors: unlocked"
