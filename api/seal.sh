#!/bin/sh
# Runs the Seal workflow and waits for it: the secrets of the organizations
# given, or of every one, onto their newest data keys. It prints how many it
# sealed. One run over everybody at a time.
orgs=$(printf '%s\n' "$@" | jq -R . | jq -sc 'map(select(. != ""))')
id=seal/every-organization
[ $# -gt 0 ] && id="seal/$1"
temporal workflow execute --type Seal --task-queue lifecycle --workflow-id "$id" \
    --input "{\"Orgs\": $orgs}" -o json | jq -r '"sealed \(.result) secrets"'
