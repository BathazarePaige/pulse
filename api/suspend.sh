#!/bin/sh
# $1 puts the organization $2 on hold for abuse, because $3.
body=$(jq -cn --arg r "$3" '{kind: "abuse", reason: $r}')
sh api/admin.sh "$1" POST "/v1/tenants/$2/holds" "$body"
