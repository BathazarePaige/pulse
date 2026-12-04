#!/bin/sh
# Three hundred organizations, each asking monitor for its monitors once, each
# with a token of its own. None of them has a monitor: what we're counting is
# how many organizations there are, not what they ask.
K=$(cat tmp/signing.key)
for i in $(seq 300); do
    org=$(uuidgen | tr 'A-F' 'a-f')
    T=$(TOKEN_SIGNING_KEY=$K bin/pulse token -tenant "$org" -sub load -can monitors:read)
    curl -s -o /dev/null -H "Authorization: Bearer $T" --json '{}' \
        localhost:8082/pulse.monitor.v1.MonitorService/ListMonitors
done
