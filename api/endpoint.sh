#!/bin/sh
# Gives the organization with the ID $1 a webhook endpoint at $2, written
# straight into notify's database, with a secret of its own.
secret="whsec_$(openssl rand -base64 24)"
docker compose exec -T postgres psql -q -U pulse -d notify -c \
    "INSERT INTO webhook_endpoints (tenant_id, url, secret) VALUES ('$1', '$2', '$secret')"
