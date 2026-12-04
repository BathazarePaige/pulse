#!/bin/sh
# $1 gives the organization $2 a credit of $3 cents, because $4.
body=$(jq -cn --arg r "$4" --argjson a "$3" '{amount: $a, currency: "USD", reason: $r}')
sh api/admin.sh "$1" POST "/v1/tenants/$2/credits" "$body"
