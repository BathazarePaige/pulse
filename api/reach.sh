#!/bin/sh
# How long the latest change to the flag $1 took to reach each copy of the
# prober: from the change's transaction to that copy using it.
for log in tmp/prober-*.log; do
    jq -r --arg k "$1" --arg log "$log" 'select(.msg == "flags: changed" and .key == $k) |
        "\($log): version \(.version), enabled \(.enabled), after \(.after)"' "$log" | tail -1
done
