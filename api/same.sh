#!/bin/sh
# Asks for a monitor called $3, with the API key $1 and the Idempotency-Key
# $2, and prints the status, and whether the answer is a replay.
body=$(jq -cn --arg n "$3" '{name: $n, url: "https://release.acme.test/health"}')
curl -s -o /dev/null -w '%{http_code} replayed: %header{idempotent-replayed}\n' \
    -H "Authorization: Bearer $1" -H "Idempotency-Key: $2" --json "$body" localhost:8080/v1/monitors
