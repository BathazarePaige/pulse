#!/bin/sh
# The ID of the monitor called $1.
docker compose exec -T postgres psql -U pulse -d monitor -tAc "SELECT id FROM monitors WHERE name = '$1'"
