#!/bin/sh
# $1 turns the flag $2 on for $3 percent of organizations, because $4.
body=$(jq -cn --argjson p "$3" --arg r "$4" '{enabled: true, percent: $p, reason: $r}')
sh api/admin.sh "$1" POST "/v1/flags/$2" "$body"
