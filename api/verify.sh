#!/bin/sh
# Walks the whole trail of the organization whose cookie is in tmp/$1.jar.
curl -s -b "tmp/$1.jar" localhost:8080/v1/audit/verify | jq -c .
