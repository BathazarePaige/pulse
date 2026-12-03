#!/bin/sh
# The newest invoice of the organization whose slug is $1, line by line,
# straight from billing's own tables.
org=$(docker compose exec -T postgres psql -U pulse -d identity -tAc \
    "SELECT id FROM organizations WHERE slug = '$1'")
docker compose exec -T postgres psql -U pulse -d billing -c "
SELECT i.number AS invoice, i.status, l.description, l.amount AS cents, i.total
FROM invoices i JOIN invoice_lines l ON l.invoice_id = i.id
WHERE i.tenant_id = '$org' AND i.number = (SELECT max(number) FROM invoices WHERE tenant_id = '$org')
ORDER BY l.amount DESC"
