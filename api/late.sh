#!/bin/sh
# The usage events stored in the last ten seconds: how many, and how late the
# latest of them got here, by their own clock.
sh api/ch.sh -q "SELECT count() AS events, max(received_at - at) AS seconds_late,
    min(at) AS oldest_at, max(at) AS newest_at
FROM usage_events WHERE received_at >= now() - 10"
