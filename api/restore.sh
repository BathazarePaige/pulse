#!/bin/sh
# Restores the backup $1 into two new databases, restored_identity and
# restored_notify, the way a restore drill would: what the backup holds, and
# nothing else.
for db in identity notify; do
    docker compose exec -T postgres dropdb -U pulse --if-exists restored_$db 2>/dev/null
    docker compose exec -T postgres createdb -U pulse restored_$db
    docker compose exec -T postgres psql -q -U pulse -d restored_$db -f - < tmp/backups/$1/$db.sql >/dev/null
done
echo "restored $1 into restored_identity and restored_notify"
