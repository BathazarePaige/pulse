#!/bin/sh
# What's left of the erased organization $1: its tombstone, and the report
# of what every service removed and kept.
docker compose exec -T postgres psql -U pulse -d identity -c "SELECT name, slug, state,
    created_at::date AS created, state_changed_at::timestamp(0) AS erased FROM organizations WHERE id = '$1'"
docker compose exec -T postgres psql -U pulse -d identity -tAc \
    "SELECT report FROM erasures WHERE organization_id = '$1'" | jq -r '.[] |
    (.Step + "                      " | .[0:22]) as $step | ("" | . + "                      ") as $pad |
    [.Rows | to_entries[] | select(.value > 0) | "\(.key) \(.value)"] as $rows |
    ([range(0; $rows | length; 4) as $i | $rows[$i:$i + 4] | join(", ")] | if length == 0 then ["nothing"] else . end | to_entries |
        map((if .key == 0 then $step else $pad end) + " " + .value) | join("\n")),
    (if .Kept then $pad + " kept: " + (.Kept | keys | join(", ")) else empty end)'
