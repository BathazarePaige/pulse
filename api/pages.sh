#!/bin/sh
# Every monitor the API key $1 can see, $2 to a page, the way any client should
# read a list: send next_cursor back as it is, and stop when there's none.
cursor=""
while :; do
    page=$(curl -s -H "Authorization: Bearer $1" "localhost:8080/v1/monitors?limit=$2&cursor=$cursor")
    echo "$page" | jq -r '"page: " + ([.monitors[].name] | join(", "))'
    cursor=$(echo "$page" | jq -r '.next_cursor // empty')
    [ -n "$cursor" ] || break
done
