#!/bin/sh
# Logs $1 in to the organization $2, and keeps the session cookie in tmp/$2.jar.
mkdir -p tmp
body=$(jq -cn --arg e "$1" --arg o "$2" '{email: $e, organization: $o, password: "correct-horse-battery"}')
curl -sf -o /dev/null -c "tmp/$2.jar" --json "$body" localhost:8080/v1/login
