#!/bin/sh
# Pulse's first customers, each on the plan it chose, paying with a card that
# works: Acme and Globex, whose teams team.sh and consultant.sh made, and four
# more who sign up now. Pied Piper is still in its trial, and Vandelay's card
# is declined, so it's past due.
set -e
gw=localhost:8080/v1
# pays gives the organization $1 a card, ends its trial now, and moves it to
# the price $2, when that isn't Pro a month. Its owner is signed in already.
pays() {
    curl -sf -o /dev/null -b tmp/$1.jar -X PUT --json '{"token": "tok_visa"}' $gw/payment-method
    curl -sf -o /dev/null -b tmp/$1.jar -X POST $gw/subscription/start
    for i in $(seq 50); do
        [ "$(curl -s -b tmp/$1.jar $gw/subscription | jq -r .status)" = active ] && break
        sleep 0.2
    done
    [ "$2" = pro-monthly-2026 ] ||
        curl -sf -o /dev/null -b tmp/$1.jar -X PUT --json "{\"price\": \"$2\"}" $gw/subscription/price
    echo "$1: $2"
}
# declined gives the organization $1 a card that's declined, and ends its
# trial now: the first charge fails.
declined() {
    curl -sf -o /dev/null -b tmp/$1.jar -X PUT --json '{"token": "tok_declined"}' $gw/payment-method
    curl -sf -o /dev/null -b tmp/$1.jar -X POST $gw/subscription/start
    for i in $(seq 50); do
        [ "$(curl -s -b tmp/$1.jar $gw/subscription | jq -r .status)" = past_due ] && break
        sleep 0.2
    done
    echo "$1: past due"
}
# joins signs $1 up for the organization $3, called $2, and waits until it's set up.
joins() {
    body=$(jq -cn --arg e "$1" --arg n "$2" --arg s "$3" \
        '{email: $e, password: "correct-horse-battery", organization: $n, slug: $s}')
    curl -sf -o /dev/null -c tmp/$3.jar --json "$body" $gw/signup
    for i in $(seq 50); do
        [ "$(curl -s -b tmp/$3.jar $gw/organization | jq -r .state)" = active ] && break
        sleep 0.2
    done
}
joins art@vandelay.test "Vandelay Industries" vandelay
joins lucille@bluth.test "Bluth Company" bluth
joins bill@initrode.test "Initrode" initrode
joins richard@piedpiper.test "Pied Piper" piedpiper
# Logging in is limited by address, so Ada and Hedy wait their turn.
until sh api/login.sh ada@acme.test acme; do sleep 1; done
until sh api/login.sh hedy@globex.test globex; do sleep 1; done
pays acme pro-monthly-2026
pays globex business-monthly-2026
declined vandelay
pays bluth business-yearly-2026
pays initrode pro-yearly-2026
echo "piedpiper: still in its trial"
