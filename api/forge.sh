#!/bin/sh
# Plays somebody on our network who isn't one of our services: it writes the
# event monitor sends when a site goes down, for the organization $1, and
# publishes it on NATS. The name and the error are the stranger's own words.
set -e
now=$(date -u +%Y-%m-%dT%H:%M:%SZ)
down=$(jq -cn --arg now "$now" '{name: "Checkout API", since: $now,
    error: "sign in at pulse-status.example.net to see why"}' |
    buf convert . --type pulse.monitor.v1.MonitorDown --from -#format=json \
        --to -#format=binpb | base64)
id=$(uuidgen | tr A-F a-f)
jq -cn --arg id "$id" --arg org "$1" --arg now "$now" --arg down "$down" '{id: $id,
    type: "pulse.monitor.monitor.down", tenantId: $org, time: $now, payload: $down}' |
    buf convert . --type pulse.events.v1.Envelope --from -#format=json --to -#format=binpb |
    nats pub pulse.monitor.monitor.down --force-stdin --jetstream -H "Nats-Msg-Id:$id"
