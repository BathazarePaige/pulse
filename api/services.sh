#!/bin/sh
# The rest of Pulse, for a demo: identity, monitor, entitlements, notify,
# payfake and the gateway, built and started in the background, with a log
# each in tmp/. Ctrl-C stops them all.
mkdir -p tmp
for s in identity monitor entitlements notify payfake gateway; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in identity monitor entitlements notify payfake; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
TOKEN_SIGNING_KEY=$(cat tmp/signing.key) bin/gateway > tmp/gateway.log 2>&1 &
trap "kill $pids $!" INT TERM
echo "services: identity, monitor, entitlements, notify, payfake and the gateway are running"
wait
