#!/bin/sh
# Logs in as $1 of organization $2, asks for $3 new monitors one after the
# other, and counts the answers: 201 is a new monitor, and 402 is the plan.
set -e
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
login=$(jq -cn --arg e "$1" --arg o "$2" \
    '{email: $e, organization: $o, password: "correct-horse-battery"}')
curl -s -o /dev/null -c "$jar" --json "$login" localhost:8080/v1/login
for i in $(seq "$3"); do
    site=$(jq -cn --arg n "$2 site $i" '{name: $n, url: "http://localhost:9900/ok"}')
    curl -s -o /dev/null -w '%{http_code}\n' -b "$jar" --json "$site" localhost:8080/v1/monitors
done | uniq -c
