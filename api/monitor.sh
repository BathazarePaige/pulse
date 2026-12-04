#!/bin/sh
# Ada adds a monitor called $1, signed in as she is in tmp/acme.jar. It prints
# what support would have from a ticket: the request's ID, its status and how
# long it took. The ID is also kept in tmp/request.id.
body=$(jq -cn --arg n "$1" '{name: $n, url: "http://localhost:9900/sites/checkout"}')
curl -s -o /dev/null -D tmp/headers -w '%{http_code} in %{time_total}s\n' \
    -b tmp/acme.jar --json "$body" localhost:8080/v1/monitors
grep -i '^x-request-id' tmp/headers | cut -d' ' -f2 | tr -d '\r' | tee tmp/request.id
