#!/bin/sh
# How many series Prometheus keeps for the call duration histogram that
# services answer with, for $1 (default: monitor).
curl -s localhost:9090/api/v1/query --data-urlencode \
    "query=count(rpc_server_call_duration_seconds_bucket{job=\"${1:-monitor}\"})" |
    jq -r '"series: \(.data.result[0].value[1] // 0)"'
