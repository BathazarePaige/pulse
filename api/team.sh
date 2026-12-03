#!/bin/sh
# A team, made the way anybody would make one: Ada signs up for Acme Inc,
# confirms her address from the email she gets, and invites Grace, who accepts
# from hers. The links are read out of Mailpit. It prints Acme's ID.
set -e
gw=localhost:8080/v1
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
# link waits for an email to $1 with a link in it, and prints the link.
link() {
    for i in $(seq 50); do
        for id in $(curl -s "localhost:8025/api/v1/search?query=to:$1" | jq -r '.messages[].ID'); do
            found=$(curl -s "localhost:8025/api/v1/message/$id" | jq -r .HTML |
                grep -o 'http://[^"]*token=[A-Z2-7]*' | head -1)
            [ -n "$found" ] && echo "$found" && return
        done
        sleep 0.2
    done
}
body='{"email": "ada@acme.test", "password": "correct-horse-battery",
    "organization": "Acme Inc", "slug": "acme"}'
org=$(curl -sf -c "$jar" --json "$body" $gw/signup | jq -r .organization_id)
curl -sf -o /dev/null "$(link ada@acme.test)"
# A new organization is set up in a moment, and invites people once it's active.
for i in $(seq 50); do
    [ "$(curl -s -b "$jar" $gw/organization | jq -r .state)" = active ] && break
    sleep 0.2
done
invite='{"email": "grace@acme.test", "role": "member"}'
curl -sf -o /dev/null -b "$jar" --json "$invite" $gw/invitations
token=$(link grace@acme.test | sed 's/.*token=//')
curl -sf -o /dev/null --json "{\"organization\": \"acme\", \"token\": \"$token\",
    \"password\": \"correct-horse-battery\"}" $gw/invitations/accept
echo "$org"
