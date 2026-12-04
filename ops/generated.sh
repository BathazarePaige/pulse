#!/bin/sh
# Generated code is never edited by hand. Here it's made again from its
# sources, and has to come out exactly as it is: a file that changes means a
# source changed without it, or somebody edited what a tool writes.
set -eu
mkdir -p tmp
sums() { find gen internal/*/db api/*.gen.go -type f | sort | xargs shasum -a 256; }
sums > tmp/generated.before
make -s proto sqlc openapi > /dev/null
sums > tmp/generated.after
changed=$(diff tmp/generated.before tmp/generated.after | awk '/^[<>]/ {print $3}' | sort -u)
[ -z "$changed" ] && exit 0
echo "$changed" | sed 's/$/ was out of date with its source/'
exit 1
