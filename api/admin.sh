#!/bin/sh
# Calls admin as $1, signed in by signin.sh: $2 is the method, $3 the path,
# and $4, when there is one, the JSON body.
if [ -n "$4" ]; then
    curl -s -b "tmp/$1.jar" -X "$2" --json "$4" "localhost:8089$3"
else
    curl -s -b "tmp/$1.jar" -X "$2" "localhost:8089$3"
fi
