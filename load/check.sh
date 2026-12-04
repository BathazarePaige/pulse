#!/bin/sh
# A customer checks a slow site by hand: monitor visits it now, and the site
# takes three seconds to answer. It prints the status, and how long it took.
rm -f tmp/check.out
key=$(jq -r '.[1].key' tmp/tenants.json)
site=$(jq -cn --arg n "slow site $(date +%s)" '{name: $n, url: "http://localhost:9900/slow"}')
id=$(curl -s -H "Authorization: Bearer $key" --json "$site" localhost:8080/v1/monitors | jq -r .id)
echo "check: visiting a slow site"
curl -s -o /dev/null -w 'check: %{http_code} in %{time_total}s\n' -X POST \
    -H "Authorization: Bearer $key" "localhost:8080/v1/monitors/$id/checks" | tee tmp/check.out
