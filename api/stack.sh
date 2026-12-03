#!/bin/sh
# What today's demos need: identity, monitor, entitlements, billing for the
# trial every new organization gets, notify for the emails, the target site,
# and two copies of the gateway, the second on 8091, the way production runs
# several behind a load balancer. Both sign with one key. Each logs to tmp/.
# Ctrl-C stops them all.
mkdir -p tmp
[ -f tmp/signing.key ] || openssl rand -base64 32 > tmp/signing.key
export TOKEN_SIGNING_KEY="$(cat tmp/signing.key)"
services="identity gateway monitor entitlements billing notify pulse"
for s in $services; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in identity gateway entitlements billing notify; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
HTTP_ADDR=:8091 bin/gateway > tmp/gateway-2.log 2>&1 &
pids="$pids $!"
EGRESS_ALLOW=127.0.0.1:9900 bin/monitor > tmp/monitor.log 2>&1 &
pids="$pids $!"
bin/pulse target > tmp/target.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: two gateways, identity, monitor, entitlements, billing, notify and the target are running"
wait
