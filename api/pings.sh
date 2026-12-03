#!/bin/sh
# Ada sends a test to Acme's endpoint twice a second, $1 times, and the
# receiver checks each signature: requests that keep working while secrets move.
sh api/login.sh ada@acme.test acme
echo "pinging Acme's endpoint twice a second"
hook=localhost:8080/v1/webhook-endpoints/$(cat tmp/acme-hook)
for i in $(seq $1); do
    curl -s -o /dev/null -b tmp/acme.jar -X POST $hook/test
    sleep 0.5
done
