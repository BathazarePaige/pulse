#!/bin/sh
# How many transactions identity's and monitor's databases commit a second,
# counted by Postgres itself over five seconds.
q="SELECT datname, xact_commit FROM pg_stat_database WHERE datname IN ('identity', 'monitor')"
before=$(docker compose exec -T postgres psql -U pulse -tA -F' ' -c "$q")
sleep 5
docker compose exec -T postgres psql -U pulse -tA -F' ' -c "$q" | while read -r db n; do
    was=$(echo "$before" | awk -v db="$db" '$1 == db {print $2}')
    echo "$db: $(( (n - was) / 5 )) commits a second"
done
