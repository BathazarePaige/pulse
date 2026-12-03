#!/bin/sh
# Asks the gateway for a whole copy of the organization $1 at once, the way
# the first version does it, and says what came back, after how long, and
# how much memory the gateway needed meanwhile.
sh api/peak.sh gateway curl -s -o /dev/null -b tmp/$1.jar \
    -w "%{http_code} after %{time_total}s, %{size_download} bytes\n" localhost:8080/v1/export-now
