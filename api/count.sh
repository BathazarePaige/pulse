#!/bin/sh
# How many monitors called $1 there are.
docker compose exec -T postgres psql -U pulse -d monitor -tAc \
    "SELECT count(*) || ' called $1' FROM monitors WHERE name = '$1'"
