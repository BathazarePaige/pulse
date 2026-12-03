#!/bin/sh
# The tables that only ever grow, in every service: how many rows each one
# has, and how much disk it takes with its indexes. The ten biggest, and
# then all of them together.
tables="identity:sessions,invitations,email_tokens,processed_events,outbox
notify:notifications,deliveries,inbox,webhook_messages,webhook_deliveries,webhook_attempts
notify:account_emails,processed_events,outbox
monitor:idempotency_keys,processed_events
billing:provider_events,processed_events,outbox
entitlements:overrides,processed_events,outbox
metering:periods,processed_events,outbox
audit:processed_events,outbox"
for line in $tables; do
    db=${line%%:*}
    for t in $(echo ${line#*:} | tr , ' '); do
        echo "SELECT '$db', '$t', count(*), pg_total_relation_size('$t') FROM $t;"
    done | docker compose exec -T postgres psql -U pulse -d $db -tA -F ' '
done | sort -k4 -n -r | awk '
    { n++; rows += $3; bytes += $4 }
    n <= 10 { printf "%-13s %-19s %10d rows %8.1f MB\n", $1, $2, $3, $4 / 1e6 }
    END { printf "%-13s %-19s %10d rows %8.1f MB\n", "all " n, "tables", rows, bytes / 1e6 }'
