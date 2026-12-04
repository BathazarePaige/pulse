#!/bin/sh
# Signs $1@pulse.test in to admin the way a browser does: admin sends us to
# Pulse's identity provider, we fill in its form, and it sends us back with a
# code. The staff session ends up in tmp/$1.jar, for the other scripts.
jar=tmp/$1.jar
rm -f "$jar"
form=$(curl -s -c "$jar" -b "$jar" -L -o /dev/null -w '%{url_effective}' localhost:8089/login)
curl -s -c "$jar" -b "$jar" -L -o /dev/null --data-urlencode "login=$1@pulse.test" \
    --data-urlencode "password=dex-password" "$form"
me=$(curl -s -b "$jar" localhost:8089/v1/me)
if [ "$(echo "$me" | jq -r '.email // empty')" = "" ]; then
    echo "$1@pulse.test: not signed in"
    exit 1
fi
echo "$me" | jq -c '{name, role, permissions}'
