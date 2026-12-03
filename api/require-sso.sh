#!/bin/sh
# The organization with the slug $1 requires single sign-on through Dex from
# now on: what its owner would set at PUT /v1/sso on the Business plan,
# written straight into identity's database.
docker compose exec -T postgres psql -q -U pulse -d identity -c "
INSERT INTO sso_connections (tenant_id, issuer, client_id, client_secret, default_role, enforced)
SELECT id, 'http://localhost:5556/dex', 'pulse', 'pulse-dev-secret', 'member', true
FROM organizations WHERE slug = '$1'"
