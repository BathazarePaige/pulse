#!/bin/sh
# The restore drill, the way it runs every week by itself: the newest backup
# goes into a Postgres of its own, made for the drill and thrown away after,
# and it has to come back whole. Any check that fails fails the drill.
set -eu
start=$(date +%s)
docker run -d --rm --name pulse-drill -e POSTGRES_USER=pulse -e POSTGRES_PASSWORD=pulse \
    -v "$PWD/deploy/postgres:/docker-entrypoint-initdb.d:ro" postgres:18.7-alpine >/dev/null
trap 'docker rm -f pulse-drill >/dev/null' EXIT
until docker exec pulse-drill pg_isready -q -h 127.0.0.1 -U pulse; do sleep 1; done
PG="docker exec -i pulse-drill" sh ops/restore.sh "$@"
q() { docker exec pulse-drill psql -U pulse -d "$1" -Atc "$2"; }
failed=0
check() {
    if [ "$2" = "$3" ]; then echo "ok    $1"; else echo "FAIL  $1: $2"; failed=1; fi
}
# What came back, in numbers a person can compare with what they expect.
echo "      organizations $(q identity 'SELECT count(*) FROM organizations')," \
    "monitors $(q monitor 'SELECT count(*) FROM monitors')," \
    "audit entries $(q audit 'SELECT count(*) FROM entries')"
# The app roles still can't write goose's table, in any database.
writes=$(for f in tmp/backups/$(ls tmp/backups | tail -n 1)/*/*.dump; do
    db=$(basename "$f" .dump)
    q "$db" "SELECT has_table_privilege('${db}_app', 'goose_db_version', 'INSERT, UPDATE, DELETE')"
done | sort -u)
check "no app role can write goose_db_version" "$writes" f
# A sequence comes back where it was, so the next number is a new one.
versions='SELECT last_value >= (SELECT coalesce(max(version), 0) FROM flags) FROM flag_versions'
check "sequences are where their rows are" "$(q entitlements "$versions")" t
# An organization that was erased stays erased: none of its keys came back.
erased=$(q identity "SELECT coalesce(string_agg(quote_literal(id), ','), 'NULL')
    FROM organizations WHERE state = 'erased'")
keys="SELECT count(*) FROM data_keys WHERE tenant_id IN ($erased)"
check "erased organizations have no keys" "$(q identity_keys "$keys")$(q notify_keys "$keys")" 00
echo "drill took $(($(date +%s) - start)) s"
exit $failed
