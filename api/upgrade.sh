#!/bin/sh
# Logs in as $1 of organization $2, moves it to the price $3, and then asks for
# one more monitor until the product says yes. It prints how long that took,
# from the moment billing answered.
set -e
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
ms() { perl -MTime::HiRes=time -e 'printf "%d", time * 1000'; }
login=$(jq -cn --arg e "$1" --arg o "$2" \
    '{email: $e, organization: $o, password: "correct-horse-battery"}')
site=$(jq -cn --arg n "$2 one more" '{name: $n, url: "http://localhost:9900/ok"}')
curl -s -o /dev/null -c "$jar" --json "$login" localhost:8080/v1/login
price=$(jq -cn --arg p "$3" '{price: $p}')
curl -s -o /dev/null -b "$jar" -X PUT --json "$price" localhost:8080/v1/subscription/price
start=$(ms) tries=1
until [ "$(curl -s -o /dev/null -w '%{http_code}' -b "$jar" --json "$site" \
    localhost:8080/v1/monitors)" = 201 ]; do
    tries=$((tries + 1))
done
echo "allowed $(($(ms) - start)) ms after the change, on try $tries"
