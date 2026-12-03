#!/bin/sh
# Changes the flag $1, because $2, as the rest says: enabled=true, percent=10,
# alwaysOn=<id>,<id>, alwaysOff=<id>. What it leaves out stays as it is. It
# signs a staff token with the gateway's key, the way the admin service will,
# and calls entitlements itself: staff calls never pass the public gateway.
set -e
key=$1 reason=$2
shift 2
flags=localhost:8084/pulse.entitlements.v1.FlagService
change=$(curl -s --json '{}' $flags/ListFlags | jq -c --arg k "$key" --arg r "$reason" \
    '.flags[] | select(.key == $k) | {key, enabled, percent, alwaysOn, alwaysOff, reason: $r}')
for set in "$@"; do
    change=$(echo "$change" | jq -c --arg f "${set%%=*}" --arg v "${set#*=}" \
        'if $f | startswith("always") then .[$f] = ($v | split(",")) else .[$f] = ($v | fromjson) end')
done
token=$(TOKEN_SIGNING_KEY=$(cat tmp/signing.key) go run ./cmd/pulse token \
    -sub ops@pulse.test -can flags:write)
curl -s -H "Authorization: Bearer $token" --json "$change" $flags/SetFlag | jq -r '.flag // . |
    if .key then "\(.key) v\(.version): enabled \(.enabled // false), \(.percent // 0)%," +
        " always on for \(.alwaysOn // [] | length), always off for \(.alwaysOff // [] | length)"
    else . end'
