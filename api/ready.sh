#!/bin/sh
# Waits until Acme's newest copy is ready, or has failed, and says how long
# it took and how big it is.
for i in $(seq 600); do
    copy=$(curl -s -b tmp/acme.jar localhost:8080/v1/exports | jq -c '.exports[0]')
    status=$(echo "$copy" | jq -r .status)
    [ "$status" = ready ] || [ "$status" = failed ] && break
    sleep 0.5
done
echo "$copy" | jq -c '{status, bytes, sha256: .sha256[0:16], error}'
