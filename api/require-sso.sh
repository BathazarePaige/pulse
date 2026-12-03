#!/bin/sh
# The organization with the slug $1 requires single sign-on through Dex from
# now on. An override lets it, the way staff would for a deal, and its owner,
# logged in with login.sh, sets it at PUT /v1/sso: the client secret is sealed
# on its way in.
set -e
org=$(curl -sf -b "tmp/$1.jar" localhost:8080/v1/organization | jq -r .id)
sh api/override.sh "$org" sso 1 2030-01-01T00:00:00Z "a deal" >/dev/null
sso='{"issuer": "http://localhost:5556/dex", "client_id": "pulse", "client_secret": "pulse-dev-secret",
    "default_role": "member", "enforced": true}'
curl -sf -o /dev/null -b "tmp/$1.jar" -X PUT --json "$sso" localhost:8080/v1/sso
