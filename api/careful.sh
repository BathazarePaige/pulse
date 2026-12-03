#!/bin/sh
# Acme does what a careful customer does. Ada, its owner, watches its shop,
# connects single sign-on to its own identity provider, played by Dex (the
# plan allows it through an override, the way staff would for a deal), and
# adds a webhook endpoint: our receiver on port 9901. And Grace turns
# two-factor on. It keeps the endpoint's ID and secret in tmp/, for the
# receiver, and prints them.
set -e
gw=localhost:8080/v1
sh api/login.sh ada@acme.test acme
monitor=$(curl -sf -b tmp/acme.jar --json '{"name": "Shop", "url": "http://localhost:9900/ok"}' \
    $gw/monitors | jq -r .id)
for i in 1 2 3; do
    curl -sf -o /dev/null -b tmp/acme.jar -X POST $gw/monitors/$monitor/checks
done
org=$(curl -sf -b tmp/acme.jar $gw/organization | jq -r .id)
sh api/override.sh "$org" sso 1 2030-01-01T00:00:00Z "a deal" >/dev/null
sso='{"issuer": "http://localhost:5556/dex", "client_id": "pulse",
    "client_secret": "pulse-dev-secret", "default_role": "member"}'
curl -sf -o /dev/null -b tmp/acme.jar -X PUT --json "$sso" $gw/sso
hook=$(curl -sf -b tmp/acme.jar --json '{"url": "http://127.0.0.1:9901/pulse"}' $gw/webhook-endpoints)
echo "$hook" | jq -r .endpoint.id > tmp/acme-hook
echo "$hook" | jq -r .secret > tmp/acme-hook.secret
sh api/login.sh grace@acme.test acme
secret=$(curl -sf -b tmp/acme.jar -X POST $gw/two-factor | jq -r .secret)
code=$(bin/pulse totp "$secret")
curl -sf -o /dev/null -b tmp/acme.jar --json "{\"code\": \"$code\"}" $gw/two-factor/confirm
echo "Acme: a monitor, single sign-on, an endpoint $(cat tmp/acme-hook), and two-factor for Grace"
