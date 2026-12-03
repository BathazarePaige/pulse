#!/bin/sh
# What today's demos need: identity, the gateway, monitor, entitlements,
# billing, notify, and the target site. Payfake runs on its own, because it
# keeps its customers in memory, and a restart of the stack would lose them. A
# closed organization is kept two minutes here, not thirty days, and an unpaid
# invoice suspends in fifteen seconds. Each logs to tmp/. Ctrl-C stops them all.
mkdir -p tmp
export GRACE_PERIOD=2m DUNNING_RETRIES=5s DUNNING_GRACE=15s
services="identity gateway monitor entitlements billing notify pulse"
for s in $services; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in identity gateway entitlements billing notify; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
EGRESS_ALLOW=127.0.0.1:9900 bin/monitor > tmp/monitor.log 2>&1 &
pids="$pids $!"
bin/pulse target > tmp/target.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: identity, gateway, monitor, entitlements, billing, notify and target are running"
wait
