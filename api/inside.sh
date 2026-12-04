#!/bin/sh
# Plays something inside our network that holds an internal token, as every
# service does: any customer's will do, for the organization $1. It asks three
# services for what only one other service should ask them, and prints what
# each one answered.
T=$(TOKEN_SIGNING_KEY=$(cat tmp/signing.key) bin/pulse token -tenant "$1")
ask() {
    printf '%-18s ' "$2"
    curl -s "localhost:$1/$3/$2" -H "Authorization: Bearer $T" --json "$4" | cut -c1-90
    echo
}
ask 8086 SendAccountEmail pulse.notify.v1.NotificationService '{"kind": "ACCOUNT_EMAIL_RESET",
    "to": "ada@acme.test", "link": "https://pulse-login.example.net/reset",
    "expiresAt": "2030-01-01T00:00:00Z"}'
ask 8081 LookupAPIKey pulse.identity.v1.APIKeyService '{"key": "pulse_000000000000_x"}'
T= ask 8084 ListFlags pulse.entitlements.v1.FlagService '{}'
