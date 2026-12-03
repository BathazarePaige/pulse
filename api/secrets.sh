#!/bin/sh
# Looks through every file of the copy in $1 for what must never be in it:
# Acme's webhook secret, its single sign-on client secret, and anything of
# Globex's. It prints how many lines have each one.
all() { find "$1" -name '*.gz' -exec gunzip -c {} \; ; cat "$1"/manifest.json; }
echo "webhook secret:     $(all $1 | grep -c "$(cat tmp/acme-hook.secret)")"
echo "client secret:      $(all $1 | grep -c pulse-dev-secret)"
echo "anything of Globex: $(all $1 | grep -ci globex)"
