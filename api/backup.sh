#!/bin/sh
# Backs up identity's and notify's databases the way an operator would, with
# pg_dump, into tmp/backups/$1/. Their keys databases are backed up apart,
# and aren't in here.
set -e
mkdir -p tmp/backups/$1
for db in identity notify; do
    docker compose exec -T postgres pg_dump -U pulse --no-owner --no-privileges -d $db \
        > tmp/backups/$1/$db.sql
done
wc -c tmp/backups/$1/*.sql
