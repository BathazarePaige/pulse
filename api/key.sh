#!/bin/sh
# Makes an API key called $2 for the organization whose cookie is in
# tmp/$1.jar, with the scopes that follow, and prints its secret.
org=$1 name=$2
shift 2
body=$(jq -cn --arg n "$name" '{name: $n, scopes: $ARGS.positional}' --args "$@")
curl -s -b "tmp/$org.jar" --json "$body" localhost:8080/v1/api-keys | jq -r .secret
