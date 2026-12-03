#!/bin/sh
# Every customer with a period going on, from monitor's own records: the
# checks that ran since the period started, and the turns that were skipped.
q() { docker compose exec -T postgres psql -U pulse -d "$1" -tA -F '|' -c "$2" </dev/null; }
q metering "SELECT tenant_id, start_at FROM periods WHERE start_at <= now() AND end_at > now()" |
while IFS='|' read -r org start; do
    slug=$(q identity "SELECT slug FROM organizations WHERE id = '$org'")
    q monitor "SELECT count(*) FILTER (WHERE NOT skipped), count(*) FILTER (WHERE skipped)
        FROM check_results WHERE tenant_id = '$org' AND started_at >= '$start'" |
        awk -F '|' -v who="$slug" '{ printf "%-8s %4d ran, %4d skipped\n", who, $1, $2 }'
done
