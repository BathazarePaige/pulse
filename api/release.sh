#!/bin/sh
# What Acme's deploy script does when it ships a release: with the API key $1,
# through the address $2, it adds a monitor called $3. Like most HTTP clients,
# it gives up on an answer after a second, and tries again.
body=$(jq -cn --arg n "$3" '{name: $n, url: "https://release.acme.test/health"}')
# One key for the release, made once, so every try is the same request.
key=$(uuidgen)
curl -s --max-time 1 --retry 2 -H "Authorization: Bearer $1" -H "Idempotency-Key: $key" \
    -o tmp/release.json -w 'replayed: %header{idempotent-replayed}\n' --json "$body" "$2/v1/monitors"
jq -c '{id, name}' tmp/release.json
