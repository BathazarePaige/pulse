#!/bin/sh
# Asks analytics for Pulse's own numbers with the token an owner of the
# organization $1 gets: every permission a customer can have. Then as staff
# who work for that organization, with metrics:read and a tenant.
set -e
export TOKEN_SIGNING_KEY=$(cat tmp/signing.key)
call=localhost:8088/pulse.analytics.v1.MetricsService/GetMetrics
owner=$(go run ./cmd/pulse token -tenant "$1" -sub ada@acme.test -can members:read,members:invite,\
members:remove,roles:manage,monitors:read,monitors:write,billing:read,billing:manage,apikeys:manage,\
audit:read,sso:manage,usage:read,webhooks:manage,account:close,data:export)
echo "an owner:"
curl -s -H "Authorization: Bearer $owner" --json '{}' $call; echo
staff=$(go run ./cmd/pulse token -tenant "$1" -sub ops@pulse.test -can metrics:read)
echo "staff, working for that organization:"
curl -s -H "Authorization: Bearer $staff" --json '{}' $call; echo
