#!/bin/sh
# Acme and Globex have been on Pulse a while. Acme's shop has been watched
# every thirty seconds for a year: a million checks. Hedy has watched
# Globex's store for two days, every minute.
set -e
shop=$(docker compose exec -T postgres psql -U pulse -d monitor -tAc \
    "SELECT id FROM monitors WHERE name = 'Shop'")
sh api/year.sh "$shop" | grep -E '^ +[0-9]' | sed 's/^ */Acme: checks /'
sh api/login.sh hedy@globex.test globex
store=$(curl -sf -b tmp/globex.jar --json '{"name": "Store", "url": "http://localhost:9900/ok"}' \
    localhost:8080/v1/monitors | jq -r .id)
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
INSERT INTO check_results (id, tenant_id, monitor_id, started_at, up, status_code, total_us)
SELECT uuidv7(-(n * interval '1 minute')), tenant_id, id, now() - n * interval '1 minute', true, 200, 38000
FROM monitors, generate_series(1, 2880) AS n WHERE id = '$store';
SQL
echo "Globex: checks 2880"
sh api/login.sh ada@acme.test acme
