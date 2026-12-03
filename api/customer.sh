#!/bin/sh
# One customer, signed up the way anybody would: $1@$2.test signs up for the
# organization $3, whose slug is $2. It moves to the price $4, adds a card,
# and starts paying at once. It prints the organization's ID.
set -e
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
gw=localhost:8080/v1
body=$(jq -cn --arg e "$1@$2.test" --arg o "$3" --arg s "$2" \
    '{email: $e, password: "correct-horse-battery", organization: $o, slug: $s}')
org=$(curl -sf -c "$jar" --json "$body" $gw/signup | jq -r .organization_id)
until curl -sf -o /dev/null -b "$jar" $gw/subscription; do sleep 0.2; done
curl -s -o /dev/null -b "$jar" -X PUT --json "{\"price\": \"$4\"}" $gw/subscription/price
curl -sf -o /dev/null -b "$jar" -X PUT --json '{"token": "tok_visa"}' $gw/payment-method
curl -sf -o /dev/null -b "$jar" -X POST $gw/subscription/start
echo "$org"
