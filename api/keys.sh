#!/bin/sh
# Makes $2 API keys for the organization whose cookie is in tmp/$1.jar, and
# prints their secrets, one a line: a customer whose every script got a key.
for n in $(seq "$2"); do
    sh api/key.sh "$1" "script $n" monitors:read
done
