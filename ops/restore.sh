#!/bin/sh
# Brings every database back from a backup: the newest, unless $1 names one.
# Postgres starts with its roles and empty databases, from deploy/postgres, so
# each dump goes into the database of its name, owners and grants included. A
# backup that doesn't match its manifest isn't restored at all. PG says which
# Postgres: the stack's, unless the drill brings its own.
set -eu
PG=${PG:-docker compose exec -T postgres}
start=$(date +%s)
dir=tmp/backups/${1:-$(ls tmp/backups | tail -n 1)}
(cd "$dir" && cut -d' ' -f2- MANIFEST | shasum -a 256 --check --quiet)
for f in "$dir"/data/*.dump "$dir"/keys/*.dump; do
    db=$(basename "$f" .dump)
    $PG pg_restore -U pulse --exit-on-error --dbname "$db" < "$f"
done
n=$(wc -l < "$dir/MANIFEST" | tr -d ' ')
echo "restored $n databases from $(basename "$dir") in $(($(date +%s) - start)) s"
