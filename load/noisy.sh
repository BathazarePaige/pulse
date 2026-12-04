#!/bin/sh
# The noisy tenant asks sixty times, as fast as it can. It prints how many
# answers of each status came back, and the headers of the first refusal.
key=$(jq -r '.[0].key' tmp/tenants.json)
rm -f tmp/refused.headers
for i in $(seq 60); do
    curl -s -o /dev/null -D tmp/noisy.headers -w '%{http_code}\n' \
        -H "Authorization: Bearer $key" localhost:8080/v1/monitors
    [ -s tmp/refused.headers ] || ! grep -q ' 429' tmp/noisy.headers || cp tmp/noisy.headers tmp/refused.headers
done | sort | uniq -c
grep -i -E '^(ratelimit|retry-after)' tmp/refused.headers
