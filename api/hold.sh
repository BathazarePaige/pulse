#!/bin/sh
# Billing is slow for $1 seconds: a long migration holds its invoices table,
# and every read of an invoice waits.
docker compose exec -T postgres psql -q -U pulse -d billing -f - <<SQL >/dev/null
BEGIN;
LOCK TABLE invoices IN ACCESS EXCLUSIVE MODE;
SELECT pg_sleep($1);
COMMIT;
SQL
