#!/bin/sh
# $1 gives the organization $2 the value $4 for the entitlement $3, until the
# day $5, because $6.
body=$(jq -cn --arg k "$3" --argjson v "$4" --arg u "$5T00:00:00Z" --arg r "$6" \
    '{key: $k, value: $v, until: $u, reason: $r}')
sh api/admin.sh "$1" POST "/v1/tenants/$2/overrides" "$body"
