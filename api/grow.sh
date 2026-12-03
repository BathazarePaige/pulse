#!/bin/sh
# Tries to rewrite entry $2 of the organization with the ID $1: as the role the
# audit service connects as, and as the owner of the table.
sql="SET app.tenant_id = '$1'; UPDATE entries SET actor_name = 'somebody else' WHERE seq = $2;"
for role in audit_app audit_owner; do
    echo "as $role:"
    docker compose exec -T postgres psql -q -U $role -d audit -c "$sql" 2>&1 | sed 's/^/  /'
done
