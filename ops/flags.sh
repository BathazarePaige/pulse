#!/bin/sh
# Every flag has a date by which it's taken out, with the code it guards. Two
# months before that date the build starts to fail, until the flag is gone: a
# date that only warns is a date nobody keeps.
set -eu
go run ./cmd/migrate entitlements > /dev/null
due=$(docker compose exec -T postgres psql -U pulse -d entitlements -Atc "SELECT key || ' is due on ' ||
    remove_by FROM flags WHERE remove_by < current_date + 60 ORDER BY remove_by")
[ -z "$due" ] && exit 0
echo "$due" | sed 's/$/: take it out, and the code it guards/'
exit 1
