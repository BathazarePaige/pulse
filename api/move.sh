#!/bin/sh
# The organization $1 moves to the price $2, as its owner, who's signed in.
curl -s -b tmp/$1.jar -X PUT --json "{\"price\": \"$2\"}" localhost:8080/v1/subscription/price |
    jq -c ".subscription | {plan, price, status}"
