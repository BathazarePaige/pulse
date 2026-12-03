#!/bin/sh
# Usage events in the table, how many different ones, and how many are there
# twice: an event's ID says which fact it is.
sh api/ch.sh -q "SELECT count() AS rows, uniqExact(id) AS events, rows - events AS counted_twice
FROM usage_events"
