#!/bin/sh
# Logs in as $1@acme.test, and listens to their inbox the way a browser would:
# every new item, the moment it lands. Ctrl-C stops it.
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
body="{\"email\": \"$1@acme.test\", \"password\": \"correct-horse-battery\", \"organization\": \"acme\"}"
curl -sf -o /dev/null -c "$jar" --json "$body" localhost:8080/v1/login || exit 1
curl -sN -b "$jar" localhost:8080/v1/inbox/stream
