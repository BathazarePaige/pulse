#!/bin/sh
# Makes $1 customers for the load test, the way customers make themselves:
# each signs up through the gateway from an address of its own, waits until
# its organization is ready, makes an API key for its programs, and adds two
# monitors. Eight sign up at once. Their keys and monitors go to
# tmp/tenants.json, which the load test reads. The same customers every time.
set -e
gw=localhost:8080/v1
if [ "$1" = one ]; then
    i=$2 jar=tmp/seed/$2.jar
    body="{\"email\": \"owner@load$i.test\", \"password\": \"correct-horse-battery\",
        \"organization\": \"Load $i\", \"slug\": \"load$i\"}"
    curl -sf -o /dev/null -c "$jar" -H "X-Forwarded-For: 10.32.$((i / 250)).$((i % 250 + 1))" \
        --json "$body" $gw/signup
    for t in $(seq 150); do
        [ "$(curl -s -b "$jar" $gw/organization | jq -r .state)" = active ] && break
        sleep 0.2
    done
    scopes='{"name": "load", "scopes": ["monitors:read", "monitors:write"]}'
    key=$(curl -sf -b "$jar" --json "$scopes" $gw/api-keys | jq -r .secret)
    for m in a b; do
        curl -sf -H "Authorization: Bearer $key" \
            --json "{\"name\": \"site $m\", \"url\": \"http://localhost:9900/ok\"}" $gw/monitors | jq -r .id
    done | jq -Rn --arg key "$key" '{key: $key, monitors: [inputs]}' > "tmp/seed/$i.json"
    exit
fi
rm -rf tmp/seed && mkdir -p tmp/seed
seq "${1:-200}" | xargs -P 8 -n 1 sh "$0" one
jq -s . tmp/seed/*.json > tmp/tenants.json
jq -r '"seed: \(length) customers, \([.[].monitors[]] | length) monitors"' tmp/tenants.json
