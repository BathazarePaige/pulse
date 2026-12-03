#!/bin/sh
# What today's demos need: identity, the gateway, monitor, entitlements,
# billing, notify, audit, metering, and the target site. Payfake runs on its
# own, because it keeps its customers in memory, and a restart of the stack
# would lose them. A closed organization is kept two minutes here, not thirty
# days, and an unpaid invoice suspends in fifteen seconds. Audit signs every
# trail every ten seconds, and walks them all every fifteen. Each logs to
# tmp/. Ctrl-C stops them all.
mkdir -p tmp
export GRACE_PERIOD=2m DUNNING_RETRIES=5s DUNNING_GRACE=15s AUDIT_SIGN_EVERY=10s AUDIT_VERIFY_EVERY=15s
# The keys are made once and kept outside every database, the way production
# secrets would be: the gateway's, and audit's. The keeper's root keys are the
# development one, until tmp/root.keys says otherwise.
[ -s tmp/signing.key ] || head -c 32 /dev/urandom | base64 > tmp/signing.key
[ -s tmp/audit.key ] || head -c 32 /dev/urandom | base64 > tmp/audit.key
export TOKEN_SIGNING_KEY=$(cat tmp/signing.key) AUDIT_SIGNING_KEY=$(cat tmp/audit.key)
[ -s tmp/root.keys ] && export ROOT_KEYS=$(cat tmp/root.keys)
services="identity gateway monitor entitlements billing notify audit metering pulse"
for s in $services; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in identity gateway entitlements billing audit metering; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
EGRESS_ALLOW=127.0.0.1:9900 bin/monitor > tmp/monitor.log 2>&1 &
pids="$pids $!"
EGRESS_ALLOW=127.0.0.1:9901 bin/notify > tmp/notify.log 2>&1 &
pids="$pids $!"
bin/pulse target > tmp/target.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: identity, gateway, monitor, entitlements, billing, notify, audit, metering"
echo "and target are running"
wait
