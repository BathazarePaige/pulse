#!/bin/sh
# Ada marks her whole inbox read while old notifications are deleted: with
# "once", one DELETE of everything older than ninety days, and with
# "batches", the way the job does it. Each side says how long it took.
if [ "$1" = once ]; then
    docker compose exec -T postgres psql -q -U pulse -d notify -c '\timing on' \
        -c "DELETE FROM notifications WHERE created_at < now() - interval '90 days'" > tmp/delete.txt &
else
    docker compose exec -T postgres psql -q -U pulse -d notify -c '\timing on' \
        -c "SELECT prune('inbox', '90 days', 1000)" | grep Time | sed 's/^/one batch: /'
    bin/pulse prune notify inbox deliveries notifications > tmp/delete.txt &
fi
sleep 1
curl -s -o /dev/null -b tmp/acme.jar --json '{}' localhost:8080/v1/inbox/read \
    -w "Ada marked her inbox read: %{http_code} after %{time_total}s\n"
wait
grep -E 'notifications|inbox|deliveries|Time|^in ' tmp/delete.txt
