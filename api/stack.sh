#!/bin/sh
# What today's demos need: identity, the gateway, monitor and its prober,
# entitlements, billing, notify, audit, metering, analytics, admin, and the
# target site. Payfake runs on its
# own, because it keeps its customers in memory, and a restart of the stack
# would lose them. A closed organization is kept two minutes here, not thirty
# days, a copy's link works three minutes, not a week, and an unpaid invoice
# suspends in an hour. Audit signs every trail every ten seconds, and
# walks them all every fifteen. Each logs to tmp/. Ctrl-C stops them all.
mkdir -p tmp
export GRACE_PERIOD=2m EXPORT_LIFE=3m DUNNING_RETRIES=5s DUNNING_GRACE=1h
export AUDIT_SIGN_EVERY=10s AUDIT_VERIFY_EVERY=15s
# Every service sends its traces, metrics and logs to the collector.
export OTEL_EXPORTER_OTLP_ENDPOINT=http://localhost:4318
# The keys are made once and kept outside every database, the way production
# secrets would be: the gateway's, admin's, audit's, and the one that signs
# the links to customers' copies. The keeper's root keys are the development one, until
# tmp/root.keys says otherwise.
[ -s tmp/signing.key ] || head -c 32 /dev/urandom | base64 > tmp/signing.key
[ -s tmp/staff.key ] || head -c 32 /dev/urandom | base64 > tmp/staff.key
[ -s tmp/audit.key ] || head -c 32 /dev/urandom | base64 > tmp/audit.key
[ -s tmp/link.key ] || head -c 32 /dev/urandom | base64 > tmp/link.key
export TOKEN_SIGNING_KEY=$(cat tmp/signing.key) AUDIT_SIGNING_KEY=$(cat tmp/audit.key)
export STAFF_SIGNING_KEY=$(cat tmp/staff.key)
export LINK_SIGNING_KEY=$(cat tmp/link.key)
[ -s tmp/root.keys ] && export ROOT_KEYS=$(cat tmp/root.keys)
services="identity gateway monitor prober entitlements billing notify audit metering analytics admin pulse"
for s in $services; do
    go build -o bin/$s ./cmd/$s || exit 1
done
for s in identity gateway entitlements billing audit metering analytics admin; do
    bin/$s > tmp/$s.log 2>&1 &
    pids="$pids $!"
done
EGRESS_ALLOW=127.0.0.1:9900 bin/monitor > tmp/monitor.log 2>&1 &
pids="$pids $!"
EGRESS_ALLOW=127.0.0.1:9900 bin/prober > tmp/prober.log 2>&1 &
pids="$pids $!"
EGRESS_ALLOW=127.0.0.1:9901 bin/notify > tmp/notify.log 2>&1 &
pids="$pids $!"
bin/pulse target > tmp/target.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: identity, gateway, monitor, prober, entitlements, billing, notify, audit,"
echo "metering, analytics, admin"
echo "and target are running"
wait
