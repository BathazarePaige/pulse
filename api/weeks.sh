#!/bin/sh
# Acme watches its shop, its API and its checkout, and Globex its store. Each
# gets two weeks of checks, one a minute, written straight into analytics the
# way a backfill leaves them: a slow hour now and then, and a few outages.
# Ada and Hedy are signed in already, since customers.sh.
set -e
for m in "acme Shop" "acme API" "acme Checkout" "globex Store"; do
    set -- $m
    body=$(jq -cn --arg n "$2" '{name: $n, url: "http://localhost:9900/ok"}')
    id=$(curl -sf -b tmp/$1.jar --json "$body" localhost:8080/v1/monitors | jq -r .id)
    org=$(curl -sf -b tmp/$1.jar localhost:8080/v1/organization | jq -r .id)
    docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
        INSERT INTO check_results (tenant_id, monitor_id, started_at, id, up, status_code, error, total_us)
        SELECT '$org', '$id', at, generateUUIDv7(number), NOT down, if(down, 503, 200),
            if(down, 'the site answered 503', ''),
            if(down, 0, toUInt32(38000 * (1 + 0.4 * sin(number / 240)) * if(slow, 12, 1)))
        FROM numbers(20160)
        ARRAY JOIN [toStartOfMinute(now()) - toIntervalMinute(number + 1)] AS at
        ARRAY JOIN [cityHash64('$2', toStartOfHour(at)) % 40 = 0] AS slow
        ARRAY JOIN [cityHash64('$2', toStartOfHour(at), 'down') % 90 = 0 AND toMinute(at) < 9] AS down"
    echo "$2: two weeks of checks"
done
