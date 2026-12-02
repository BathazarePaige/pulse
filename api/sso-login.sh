#!/bin/sh
# Plays a browser through single sign-on with curl, and stops one step early:
# it prints the callback address instead of going there.
#
#   sh api/sso-login.sh <organization slug> <email> <password>
#
# The cookies are in tmp/sso.jar afterwards. A callback needs them.
set -eu
mkdir -p tmp

# Our start route, and every redirect after it, up to the provider's login form.
form=$(curl -sL -c tmp/sso.jar -o /dev/null -w '%{url_effective}' "localhost:8080/v1/sso/$1/start")
# The form, filled in. The provider answers with a redirect to its next step.
next=$(curl -s -o /dev/null -w '%{redirect_url}' -d "login=$2" -d "password=$3" "$form")
# That step answers with a redirect to our callback. We print it, and stop.
curl -s -o /dev/null -w '%{redirect_url}\n' "$next"
