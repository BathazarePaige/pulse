#!/bin/sh
# Grace consults for Globex as well as Acme. Hedy signs up for Globex,
# confirms her address, and invites grace@acme.test as an admin. Grace logs in
# to Acme, and accepts with that session: one person, one password, two
# organizations. The links come out of Mailpit, like in team.sh.
set -e
gw=localhost:8080/v1
hedy=$(mktemp) grace=$(mktemp)
trap 'rm -f "$hedy" "$grace"' EXIT
# link waits for an email to $1 about $2 with a link in it, and prints the link.
link() {
    for i in $(seq 50); do
        for id in $(curl -s -G localhost:8025/api/v1/search --data-urlencode "query=to:$1 subject:$2" |
            jq -r '.messages[].ID'); do
            found=$(curl -s "localhost:8025/api/v1/message/$id" | jq -r .HTML |
                grep -o 'http://[^"]*token=[A-Z2-7]*' | head -1)
            [ -n "$found" ] && echo "$found" && return
        done
        sleep 0.2
    done
}
body='{"email": "hedy@globex.test", "password": "correct-horse-battery",
    "organization": "Globex", "slug": "globex"}'
curl -sf -c "$hedy" --json "$body" $gw/signup | jq -r .organization_id
curl -sf -o /dev/null "$(link hedy@globex.test Confirm)"
for i in $(seq 50); do
    [ "$(curl -s -b "$hedy" $gw/organization | jq -r .state)" = active ] && break
    sleep 0.2
done
curl -sf -o /dev/null -b "$hedy" --json '{"email": "grace@acme.test", "role": "admin"}' $gw/invitations
token=$(link grace@acme.test Globex | sed 's/.*token=//')
login='{"email": "grace@acme.test", "password": "correct-horse-battery", "organization": "acme"}'
curl -sf -o /dev/null -c "$grace" --json "$login" $gw/login
curl -sf -o /dev/null -b "$grace" --json "{\"organization\": \"globex\", \"token\": \"$token\"}" \
    $gw/invitations/accept
