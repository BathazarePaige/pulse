#!/bin/sh
# Hands analytics the newest subscription change again, the way JetStream does
# when an insert worked and its ack got lost: the same envelope, the same
# event ID. The stream would drop a second publish with the event's own
# Nats-Msg-Id, so this one gets another. Then it asks ClickHouse how many
# times that change is stored.
nats stream get PULSE -S pulse.billing.subscription.changed -j > tmp/change.json
id=$(jq -r .hdrs tmp/change.json | base64 -d | tr -d '\r' | sed -n 's/^Nats-Msg-Id: //p')
jq -r .data tmp/change.json | base64 -d |
    nats pub pulse.billing.subscription.changed --force-stdin --jetstream \
        -H "Nats-Msg-Id:again-$id" >/dev/null 2>&1
sleep 2
echo "event $id, as analytics handled it:"
grep '"subscriptions: changes stored"' tmp/analytics.log | tail -n 2 |
    jq -c '{time: .time[11:19], events, rows}'
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
    SELECT count() AS times_stored FROM subscription_changes WHERE event_id = '$id'
    FORMAT PrettyCompactMonoBlock"
