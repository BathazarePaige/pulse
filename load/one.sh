#!/bin/sh
# One customer asks for its monitors: the status, how long it took, and how
# many times monitor was called to answer it.
key=$(jq -r '.[1].key' tmp/tenants.json)
curl -s -o /dev/null -D tmp/one.headers -w '%{http_code} in %{time_total}s\n' \
    -H "Authorization: Bearer $key" localhost:8080/v1/monitors
id=$(grep -i '^x-request-id' tmp/one.headers | cut -d' ' -f2 | tr -d '\r')
sleep 0.5
echo "calls monitor answered for it: $(grep -c "\"request_id\":\"$id\"" tmp/monitor.log)"
