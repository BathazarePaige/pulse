#!/bin/sh
# Gives organization $1 the value $3 for the key $2, until $4, because $5. It
# signs a staff token with the gateway's key, the way the admin service will,
# and calls entitlements itself: staff calls never pass the public gateway.
set -e
token=$(TOKEN_SIGNING_KEY=$(cat tmp/signing.key) go run ./cmd/pulse token \
    -tenant "$1" -sub ops@pulse.test -can entitlements:override)
deal=$(jq -cn --arg k "$2" --argjson v "$3" --arg u "$4" --arg r "$5" \
    '{key: $k, value: $v, expires_at: $u, reason: $r}')
call=localhost:8084/pulse.entitlements.v1.EntitlementService/SetOverride
curl -s -H "Authorization: Bearer $token" --json "$deal" $call | jq -c '.entitlements.overrides // .'
