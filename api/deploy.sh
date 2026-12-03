#!/bin/sh
# What Acme's deploy script does today, to watch each release it ships: it
# logs in as Ada, with her password, keeps her cookie, and adds a monitor.
set -e
jar=$(mktemp)
trap 'rm -f "$jar"' EXIT
login='{"email": "ada@acme.test", "password": "correct-horse-battery", "organization": "acme"}'
curl -sf -o /dev/null -c "$jar" --json "$login" localhost:8080/v1/login
release='{"name": "release 2026.12", "url": "https://release.acme.test/health"}'
curl -s -b "$jar" --json "$release" localhost:8080/v1/monitors
