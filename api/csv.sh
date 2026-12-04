#!/bin/sh
# The newest weekly report Ada got, and the link in it to the week as a CSV:
# opened signed in as Ada, and as Lucille, who owns another organization.
# Both signed in when customers.sh ran.
find='query=to:ada@acme.test subject:"your week"'
for i in $(seq 20); do
    id=$(curl -s -G localhost:8025/api/v1/search --data-urlencode "$find" | jq -r '.messages[0].ID // empty')
    [ -n "$id" ] && break
    sleep 0.5
done
link=$(curl -s "localhost:8025/api/v1/message/$id" | jq -r .Text | tr -d '\r' |
    grep -o 'http://[^ ]*/download?[^ ]*')
echo "the link: $(echo "$link" | cut -c1-76)..."
curl -s -o tmp/week.csv -w 'as Ada: %{http_code}\n' -b tmp/acme.jar "$link"
head -n 8 tmp/week.csv
curl -s -w '\n' -b tmp/bluth.jar "$link" | jq -c '{as_lucille: .status, detail}'
