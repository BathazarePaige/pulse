#!/bin/sh
# What today's demos need, besides the target: identity, the gateway, one
# prober, and two copies of notify, the second with its health on 8093. Each
# logs to tmp/. Ctrl-C stops them all.
mkdir -p tmp
for s in identity gateway prober notify; do
    go build -o bin/$s ./cmd/$s || exit 1
done
bin/identity > tmp/identity.log 2>&1 &
pids="$!"
bin/gateway > tmp/gateway.log 2>&1 &
pids="$pids $!"
EGRESS_ALLOW=127.0.0.1:9900 bin/prober > tmp/prober.log 2>&1 &
pids="$pids $!"
bin/notify > tmp/notify-1.log 2>&1 &
pids="$pids $!"
HTTP_ADDR=:8093 bin/notify > tmp/notify-2.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: identity, the gateway, a prober and two copies of notify are running"
wait
