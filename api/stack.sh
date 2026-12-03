#!/bin/sh
# What today's demos need: identity, the gateway, monitor, entitlements, billing
# for the trial every new organization gets, and notify for the emails. Each
# logs to tmp/. Ctrl-C stops them all.
mkdir -p tmp
services="identity gateway monitor entitlements billing notify"
for s in $services; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in $services; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
trap "kill $pids" INT TERM
echo "stack: identity, the gateway, monitor, entitlements, billing and notify are running"
wait
