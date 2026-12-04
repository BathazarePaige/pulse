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
# The load test plays the load balancer: it says where each customer comes from.
export TRUSTED_PROXIES=127.0.0.1/32,::1/128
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
    go build -trimpath -o bin/$s ./cmd/$s || exit 1
done
# Each service serves its profiles on a port of its own, on this laptop only:
# the gateway on 6060, identity on 6061, and so on, like their own ports.
for s in entitlements:6064 billing:6063 audit:6067 metering:6065 \
    analytics:6068 admin:6069; do
    DEBUG_ADDR=127.0.0.1:${s#*:} bin/${s%:*} > tmp/${s%:*}.log 2>&1 &
    pids="$pids $!"
done
# Identity reaches the customers' identity providers through the egress guard,
# and on this laptop the one provider is Dex.
DEBUG_ADDR=127.0.0.1:6061 EGRESS_ALLOW=127.0.0.1:5556 bin/identity > tmp/identity.log 2>&1 &
pids="$pids $!"
# The gateway serves at most 128 requests at once, and says no to more.
MAX_IN_FLIGHT=128 DEBUG_ADDR=127.0.0.1:6060 bin/gateway > tmp/gateway.log 2>&1 &
pids="$pids $!"
# Monitor is the busiest, so it asks for more connections than the kit's eight.
DATABASE_URL="postgres://monitor_app:monitor_app@localhost:5432/monitor?pool_max_conns=16" \
    DEBUG_ADDR=127.0.0.1:6062 EGRESS_ALLOW=127.0.0.1:9900 bin/monitor > tmp/monitor.log 2>&1 &
pids="$pids $!"
echo $! > tmp/monitor.pid
DEBUG_ADDR=127.0.0.1:6072 EGRESS_ALLOW=127.0.0.1:9900 bin/prober > tmp/prober.log 2>&1 &
pids="$pids $!"
DEBUG_ADDR=127.0.0.1:6066 EGRESS_ALLOW=127.0.0.1:9901 bin/notify > tmp/notify.log 2>&1 &
pids="$pids $!"
bin/pulse target > tmp/target.log 2>&1 &
pids="$pids $!"
trap "kill $pids" INT TERM
echo "stack: identity, gateway, monitor, prober, entitlements, billing, notify, audit,"
echo "metering, analytics, admin"
echo "and target are running"
wait
