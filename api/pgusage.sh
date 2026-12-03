#!/bin/sh
# Checks per organization per day, for the last thirty days, counted where the
# product keeps them: for everybody, and for Acme alone. For each, how many
# rows it read, the pages that took, and how long.
ask() {
    docker compose exec -T postgres psql -U pulse -d monitor -tA -c "
EXPLAIN (ANALYZE, BUFFERS, FORMAT JSON)
SELECT tenant_id, date_trunc('day', started_at) AS day, count(*) AS checks
FROM check_results
WHERE started_at >= now() - interval '30 days' $2
GROUP BY 1, 2" | jq -r --arg who "$1" '.[0] |
    ([.. | objects | select(."Node Type"? // "" | test("Seq Scan|Heap Scan")) |
        ."Actual Rows" * ."Actual Loops"] | max | round) as $rows |
    ((.Plan."Shared Hit Blocks" + .Plan."Shared Read Blocks") * 8 / 1024 | floor) as $mb |
    "\($who): read \($rows) rows, \($mb) MB of pages, in \(."Execution Time" | floor) ms"'
}
ask "everybody" ""
ask "Acme alone" "AND tenant_id = md5('demo/acme')::uuid"
