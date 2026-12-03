#!/bin/sh
# Gives the organization with the slug $1 a webhook endpoint at $2, through
# the API, as whoever logged in to it last with login.sh. It prints the
# endpoint's ID: the secret is sealed on its way in.
curl -sf -b "tmp/$1.jar" --json "{\"url\": \"$2\"}" localhost:8080/v1/webhook-endpoints | jq -r .endpoint.id
