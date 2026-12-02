#!/bin/sh
# Plays somebody who captured one of payfake's deliveries on its way to us, and
# sends it again: $1 is which one, 0 for the first, and "edit" changes it first.
d=$(curl -s -H 'Authorization: Bearer sk_test_payfake' localhost:8090/v1/events | jq -c ".events[$1]")
body=$(printf '%s' "$d" | jq -r .body)
[ "$2" = edit ] && body=$(printf '%s' "$body" | sed 's/failed/succeeded/g')
curl -s -w 'HTTP %{http_code}\n' -H "Payfake-Signature: $(printf '%s' "$d" | jq -r .signature)" \
    --data-binary "$body" localhost:8080/v1/webhooks/payfake
