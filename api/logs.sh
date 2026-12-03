#!/bin/sh
# Every line of today's logs that matches $1, one a line: when, which
# service, what it says, which call or route, and who the token named.
grep -hE "$1" tmp/*.log | sort | jq -r '[.time[11:19], .service, .msg,
    (.procedure // ((.method // "") + " " + (.path // ""))), "subject: " + (.subject // "-")] | @tsv' |
    column -t -s "$(printf '\t')"
