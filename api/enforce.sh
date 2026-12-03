#!/bin/sh
# The obvious quota: twice a second, ask the meter how many checks Acme has
# used since now, and the moment that's $1, pause all of Acme's monitors, the
# way the product does. A few seconds later, count the checks that really ran.
acme=$(sh api/org.sh acme)
start=$(date -u +'%Y-%m-%d %H:%M:%S')
pg() { docker compose exec -T postgres psql -q -U pulse -d monitor -tAc "$1"; }
used() {
    docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d pulse -q "
        SELECT sum(quantity) FROM usage_events
        WHERE tenant_id = '$acme' AND meter = 'checks' AND at >= '$start'"
}
pg "UPDATE monitors SET paused = false WHERE tenant_id = '$acme';
    INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
    SELECT id, tenant_id, every, now() + random() * every
    FROM monitors, make_interval(secs => interval_seconds) AS every
    WHERE tenant_id = '$acme' ON CONFLICT DO NOTHING"
echo "asking the meter about Acme twice a second, from $start"
until [ "$(used)" -ge "$1" ]; do sleep 0.5; done
pg "UPDATE monitors SET paused = true WHERE tenant_id = '$acme';
    DELETE FROM schedule WHERE tenant_id = '$acme'"
echo "the meter says $1, so Acme is paused"
sleep 5
ran=$(pg "SELECT count(*) FROM check_results WHERE tenant_id = '$acme' AND started_at >= '$start+00'")
echo "allowed $1 checks, and $ran ran"
