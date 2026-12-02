#!/bin/sh
# Adds monitors through the gateway, the way a customer would: as many as the
# first argument says, for the session cookie in the second, every one on the
# target's slow page. Eight requests go at a time.
seq "$1" | xargs -P 8 -I{} curl -s -o /dev/null -b "$2" -H 'Content-Type: application/json' \
    -d '{"name": "load {}", "url": "http://127.0.0.1:9900/slow?wait=1s", "interval_seconds": 30}' \
    localhost:8080/v1/monitors
