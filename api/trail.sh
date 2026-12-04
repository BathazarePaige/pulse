#!/bin/sh
# The audit trail of the organization whose cookie is in tmp/$1.jar, one entry
# a line, oldest first, the way a story is told. $2 is an optional filter, like
# action=monitor.*
curl -s -b "tmp/$1.jar" "localhost:8080/v1/audit/entries?limit=100&$2" | jq -r '.entries | reverse | .[] | [
    .seq, .time[11:19],
    (if .actor.kind == "key" then "key: " + .actor.name elif .actor.kind == "pulse" then "Pulse"
     elif .actor.kind == "staff" then "Pulse staff: " + .actor.name else .actor.name end),
    .action, (.target.name // .target.id)[0:26]] | @tsv' | column -t -s "$(printf '\t')"
