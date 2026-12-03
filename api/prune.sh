#!/bin/sh
# A deploy script, the kind a customer writes: it keeps the monitors in its
# own list, and deletes every other monitor it can see. Somebody added the
# checkout page by hand, and it isn't in the list. It runs with the API key
# in PULSE_API_KEY, like the pulse CLI.
keep='"API"'
api=localhost:8080/v1/monitors
curl -s -H "Authorization: Bearer $PULSE_API_KEY" $api |
    jq -r --argjson keep "[$keep]" '.monitors[] | select(.name | IN($keep[]) | not) | "\(.id) \(.name)"' |
    while read -r id name; do
        curl -s -o /dev/null -X DELETE -H "Authorization: Bearer $PULSE_API_KEY" $api/$id
        echo "deleted $name, it isn't in our list"
    done
