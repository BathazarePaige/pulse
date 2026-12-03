#!/bin/sh
# The same two pages of the monitor $1's checks, through the API with the key
# $2. The second page starts after the last check of the first, whatever
# arrives in between.
checks="localhost:8080/v1/monitors/$1/checks?limit=5"
first=$(curl -s -H "Authorization: Bearer $2" "$checks")
echo "page 1: $(echo "$first" | jq -r '[.checks[].id[-4:]] | join(" ")')"
docker compose exec -T postgres psql -q -U pulse -d monitor -c "INSERT INTO check_results
    (tenant_id, monitor_id, started_at, up) SELECT tenant_id, id, now(), true FROM monitors WHERE id = '$1'"
echo "a new check arrives"
cursor=$(echo "$first" | jq -r .next_cursor)
second=$(curl -s -H "Authorization: Bearer $2" "$checks&cursor=$cursor")
echo "page 2: $(echo "$second" | jq -r '[.checks[].id[-4:]] | join(" ")')"
