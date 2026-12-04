#!/bin/sh
# Every check a pull request must pass, one after the other: the same here as
# on GitHub. Each one is quiet unless it fails, and the first that fails stops
# the rest and shows why. The tests go last, because they take the longest.
set -u
start=$(date +%s)
for step in lint breaking generated contract chart flags vet test-race; do
    began=$(date +%s)
    if out=$(make -s "$step" 2>&1); then
        printf 'ok    %-10s %3d s\n' "$step" $(($(date +%s) - began))
    else
        printf 'FAIL  %s\n' "$step"
        echo "$out" | grep -v -E '^(make|ok |\?  )' | tail -n 6 | cut -c1-110 | sed 's/^/      /'
        exit 1
    fi
done
echo "ci: every check passed in $(($(date +%s) - start)) s"
