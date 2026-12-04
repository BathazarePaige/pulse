#!/bin/sh
# Ada's dashboard, open all day: it asks for her monitors four times a second,
# until it's stopped. Each answer's status goes to tmp/traffic.log.
mkdir -p tmp
echo "traffic: Ada's dashboard, four times a second"
while :; do
    curl -s -o /dev/null -w '%{http_code}\n' -b tmp/acme.jar localhost:8080/v1/monitors >> tmp/traffic.log
    sleep 0.25
done
