#!/bin/sh
# Gives the organization with the ID $1 as many monitors as $2 says, one for
# each of its services, written straight into monitor's database. A big
# customer, on a plan of its own.
docker compose exec -T postgres psql -q -U pulse -d monitor <<SQL
INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
SELECT '$1', 'service ' || n, 'https://service-' || n || '.globex.test/health', 60, 10
FROM generate_series(1, $2) AS n;
SELECT count(*) AS monitors FROM monitors WHERE tenant_id = '$1';
SQL
