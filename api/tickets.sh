#!/bin/sh
# Today's three tickets, set up the way they happened. Acme: Ada watches her
# shop, her API and her checkout, and Grace, a member, pauses the checkout.
# Vandelay: past due, and its script calls us again and again. Pied Piper:
# still in its trial, and promised its first month. It prints the monitors.
set -e
gw=localhost:8080/v1
for m in shop:/ api:/api/ checkout:/files/; do
    body=$(jq -cn --arg n "${m%%:*}" --arg p "${m#*:}" \
        '{name: $n, url: ("http://127.0.0.1:9900" + $p), interval_seconds: 60}')
    curl -sf -o /dev/null -b tmp/acme.jar --json "$body" $gw/monitors
done
body='{"email": "grace@acme.test", "organization": "acme", "password": "correct-horse-battery"}'
until curl -sf -o /dev/null -c tmp/grace.jar --json "$body" $gw/login; do sleep 1; done
checkout=$(curl -s -b tmp/grace.jar $gw/monitors | jq -r '.monitors[] | select(.name == "checkout") | .id')
curl -sf -o /dev/null -b tmp/grace.jar -X POST $gw/monitors/$checkout/pause
for i in $(seq 20); do curl -s -o /dev/null -b tmp/vandelay.jar $gw/monitors; done
curl -s -b tmp/acme.jar $gw/monitors | jq -c '.monitors[] | {name, paused}'
