#!/bin/sh
# Makes one of the customer's own calls as $1, inside the access access.sh
# started: $2 is the call, like pulse.monitor.v1.MonitorService/ListMonitors,
# and $3 its body.
body=${3:-'{}'}
sh api/admin.sh "$1" POST "/v1/access/$(cat "tmp/$1.access")/call/$2" "$body"
