#!/bin/sh
# Two pages of five checks of the monitor $1, newest first, the OFFSET way,
# while a new check arrives in between. Each check is the end of its ID.
page() {
    docker compose exec -T postgres psql -U pulse -d monitor -tAc "SELECT right(id::text, 4)
        FROM check_results WHERE monitor_id = '$1' ORDER BY id DESC LIMIT 5 OFFSET $2" | xargs
}
echo "page 1: $(page "$1" 0)"
docker compose exec -T postgres psql -q -U pulse -d monitor -c "INSERT INTO check_results
    (tenant_id, monitor_id, started_at, up) SELECT tenant_id, id, now(), true FROM monitors WHERE id = '$1'"
echo "a new check arrives"
echo "page 2: $(page "$1" 5)"
