#!/bin/sh
# The ID of the made-up organization named $1.
docker compose exec -T postgres psql -U pulse -d monitor -tAc \
    "SELECT DISTINCT tenant_id FROM monitors WHERE name LIKE '$1 %'"
