#!/bin/sh
# Hands analytics the newest batch of checks again, the way JetStream does
# when an insert worked and its ack got lost: the same envelope, the same
# batch ID. The stream would drop a second publish with the batch's own
# Nats-Msg-Id, so this one gets another. Then it asks ClickHouse what each
# insert of that batch did.
nats stream get PULSE -S pulse.monitor.checks.recorded -j > tmp/batch.json
batch=$(jq -r .hdrs tmp/batch.json | base64 -d | tr -d '\r' | sed -n 's/^Nats-Msg-Id: //p')
jq -r .data tmp/batch.json | base64 -d |
    nats pub pulse.monitor.checks.recorded --force-stdin --jetstream \
        -H "Nats-Msg-Id:again-$batch" >/dev/null 2>&1
sleep 2
echo "batch $batch, as analytics handled it:"
grep "$batch" tmp/analytics.log | jq -c '{time: .time[11:19], msg, checks}'
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -q "
    SYSTEM FLUSH LOGS;
    SELECT formatDateTime(event_time, '%T') AS insert_at,
        if(ProfileEvents['DuplicatedInsertedBlocks'] > 0, 'dropped, seen before', 'stored')
            AS what_clickhouse_did
    FROM system.query_log
    WHERE type = 'QueryFinish' AND Settings['insert_deduplication_token'] = '$batch'
    ORDER BY event_time FORMAT PrettyCompactMonoBlock"
