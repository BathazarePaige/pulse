#!/bin/sh
# How long Postgres takes to read a page of twenty of the monitor $1's checks,
# newest first, at three depths: with OFFSET, or with keyset as $2, which
# starts after the last ID of the page before.
how=offset
[ "$2" = keyset ] && how=keyset
sql() { docker compose exec -T postgres psql -U pulse -d monitor -tAc "$1"; }
where="tenant_id = (SELECT tenant_id FROM monitors WHERE id = '$1') AND monitor_id = '$1'"
for depth in 0 10000 999980; do
    page="ORDER BY id DESC LIMIT 20 OFFSET $depth"
    if [ $how = keyset ]; then
        last=$(sql "SELECT id FROM check_results WHERE $where ORDER BY id DESC OFFSET $depth LIMIT 1")
        page="AND id < '$last' ORDER BY id DESC LIMIT 20"
    fi
    ms=$(sql "EXPLAIN (ANALYZE, FORMAT JSON) SELECT * FROM check_results WHERE $where $page" |
        jq '.[0]["Execution Time"]')
    printf '%-6s page at row %7d: %8.2f ms\n' $how $depth "$ms"
done
