#!/bin/sh
# Backs up every Postgres database into tmp/backups/<UTC time>/, so the newest
# sorts last: one dump a database, in Postgres's own compressed format. The
# keys databases go in a folder of their own. In production that's a bucket of
# its own, that other people can open, so one stolen copy is never both the
# data and the keys that open it. The manifest lists each dump, its size and
# its checksum.
set -eu
dir=tmp/backups/$(date -u +%Y%m%dT%H%M%SZ)
mkdir -p "$dir/data" "$dir/keys"
pg() { docker compose exec -T postgres "$@"; }
for db in $(pg psql -U pulse -Atc "SELECT datname FROM pg_database
    WHERE NOT datistemplate AND datname NOT IN ('postgres', 'pulse') ORDER BY 1"); do
    case $db in *_keys) part=keys ;; *) part=data ;; esac
    pg pg_dump -U pulse --format custom --dbname "$db" > "$dir/$part/$db.dump"
done
cd "$dir"
for f in data/*.dump keys/*.dump; do
    echo "$(wc -c < "$f" | tr -d ' ') $(shasum -a 256 "$f")"
done > MANIFEST
echo "$dir: $(wc -l < MANIFEST | tr -d ' ') databases, $(du -sh . | cut -f1)"
