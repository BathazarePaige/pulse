#!/bin/sh
# Signs $1 up for a new organization called $2, with the slug $3, and prints
# the organization's ID.
body="{\"email\": \"$1\", \"password\": \"correct-horse-battery\",
    \"organization\": \"$2\", \"slug\": \"$3\"}"
curl -sf --json "$body" localhost:8080/v1/signup | jq -r .organization_id
