#!/bin/sh
# Prints the link in the newest email about a copy that's ready: what the
# owner who asked for it would click.
for i in $(seq 50); do
    id=$(curl -s -G localhost:8025/api/v1/search --data-urlencode "query=subject:copy" |
        jq -r '.messages[0].ID // empty')
    if [ -n "$id" ]; then
        curl -s "localhost:8025/api/v1/message/$id" | jq -r .Text |
            tr -d '\r' | grep -o 'http://localhost:8080/v1/exports/[^ ]*' | head -1
        exit
    fi
    sleep 0.2
done
