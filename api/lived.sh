#!/bin/sh
# Acme and Globex have been on Pulse a while. Acme watches three addresses:
# its shop every thirty seconds, its API and its checkout every minute, all
# for a year, two million checks. Hedy has watched Globex's store for two
# days, every minute.
set -e
sh api/login.sh ada@acme.test acme
for m in "Shop 30" "API 60" "Checkout 60"; do
    set -- $m
    body=$(jq -cn --arg n "$1" '{name: $n, url: "http://localhost:9900/ok"}')
    id=$(curl -sf -b tmp/acme.jar --json "$body" localhost:8080/v1/monitors | jq -r .id)
    sh api/year.sh "$id" "$2" | grep -E '^ +[0-9]' | sed "s/^ */Acme, $1: checks /"
done
sh api/login.sh hedy@globex.test globex
store=$(curl -sf -b tmp/globex.jar --json '{"name": "Store", "url": "http://localhost:9900/ok"}' \
    localhost:8080/v1/monitors | jq -r .id)
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
INSERT INTO check_results (id, tenant_id, monitor_id, started_at, due_at, up, status_code, total_us)
SELECT uuidv7(-(n * interval '1 minute')), tenant_id, id, now() - n * interval '1 minute',
    now() - n * interval '1 minute', true, 200, 38000
FROM monitors, generate_series(1, 2880) AS n WHERE id = '$store';
SQL
echo "Globex, Store: checks 2880"
sh api/login.sh ada@acme.test acme
