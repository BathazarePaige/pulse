#!/bin/sh
# Runs a check of the monitor $2 by hand, five times, with the API key $1, and
# prints each answer's status and what's left of the key's bucket.
for n in $(seq 5); do
    curl -s -o /dev/null -w '%{http_code} %header{ratelimit}\n' -X POST \
        -H "Authorization: Bearer $1" "localhost:8080/v1/monitors/$2/checks"
done
