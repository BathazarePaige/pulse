#!/bin/sh
# Takes the database $1 away for $2 seconds, the way a failover looks from a
# service: the connections it has are closed, and new ones are refused.
pg() { docker compose exec -T postgres psql -q -U pulse -d postgres -c "$1" >/dev/null; }
pg "ALTER DATABASE $1 ALLOW_CONNECTIONS false"
pg "SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = '$1'"
echo "$1 is away"
sleep "$2"
pg "ALTER DATABASE $1 ALLOW_CONNECTIONS true"
echo "$1 is back"
