#!/bin/sh
# What $1, the owner of the organization $2, can see: its monitors, its audit
# trail checked from end to end, and its webhook secret, which is sealed with
# the organization's key. Run it before a backup and after a restore.
gw=localhost:8080/v1
sh api/login.sh "$1" "$2"
names=$(curl -s -b "tmp/$2.jar" $gw/monitors | jq -r '[.monitors[].name] | join(", ")')
echo "monitors: $names"
curl -s -b "tmp/$2.jar" $gw/audit/verify |
    jq -r '"trail:    \(.entries) entries, " + (if .intact then "intact" else "BROKEN" end)'
id=$(curl -s -b "tmp/$2.jar" $gw/webhook-endpoints | jq -r '.endpoints[0].id')
curl -s -b "tmp/$2.jar" "$gw/webhook-endpoints/$id/secret" |
    jq -r '"secret:   " + (.secret // "won'"'"'t open") [0:17] + "…"'
