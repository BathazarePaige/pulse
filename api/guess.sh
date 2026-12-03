#!/bin/sh
# Twelve password guesses, each at another of Acme's accounts, and each with
# an X-Forwarded-For that says it came from somewhere new, the way a script
# hoping for a fresh limit would. It prints each answer's status.
for n in $(seq 12); do
    curl -s -o /dev/null -w '%{http_code} ' -H "X-Forwarded-For: 203.0.113.$n" \
        --json "{\"email\": \"user$n@acme.test\", \"password\": \"a guess\", \"organization\": \"acme\"}" \
        localhost:8080/v1/login
done
echo
