#!/bin/sh
# $1 asks admin to work inside the organization $2 for $3 minutes, because $4.
# It prints the access, and keeps its ID in tmp/$1.access for act.sh.
body=$(jq -cn --arg r "$4" --argjson m "$3" '{reason: $r, minutes: $m}')
access=$(sh api/admin.sh "$1" POST "/v1/tenants/$2/access" "$body")
echo "$access" | jq -r '.id // empty' > "tmp/$1.access"
echo "$access" | jq -c .
