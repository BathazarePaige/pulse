#!/bin/sh
# Lists monitors once with each API key it's given, and prints what came back.
for key in "$@"; do
    body=$(curl -s -H "Authorization: Bearer $key" "localhost:8080/v1/monitors?limit=1")
    echo "$(echo "$body" | jq -r '.status // 200')  $(echo "$key" | cut -c1-22)...  $(echo "$body" | jq -r '.detail // "ok"')"
done
