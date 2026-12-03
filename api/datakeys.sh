#!/bin/sh
# pulse keys for the service $1, with the stack's root keys. The rest of the
# arguments are the command: roots, rewrap, rotate <org>, or open <database>.
[ -s tmp/root.keys ] && export ROOT_KEYS=$(cat tmp/root.keys)
service=$1
shift
exec bin/pulse keys -service "$service" "$@"
