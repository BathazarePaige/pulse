#!/bin/sh
# A year of ordinary use, for Acme and two hundred more organizations,
# written straight into every service's database: people signing in every
# day, invitations nobody answered, alerts and their emails, a webhook or
# four a day with every attempt, API requests with idempotency keys, and the
# plumbing every event leaves behind. Nothing here is ever deleted today.
# With a service named, it adds that service's part again.
set -e
psql() { docker compose exec -T postgres psql -q -v ON_ERROR_STOP=1 -U pulse "$@"; }
one() { psql -d identity -tAc "$1"; }
acme=$(one "SELECT id FROM organizations WHERE slug = 'acme'")
ada=$(one "SELECT id FROM users WHERE email = 'ada@acme.test'")
only=${1:-all}

[ "$only" = all ] && psql -d identity <<SQL
INSERT INTO organizations (id, name, slug, created_at, state)
SELECT md5('pile' || o)::uuid, 'Customer ' || o, 'customer-' || o, now() - interval '400 days', 'active'
FROM generate_series(1, 200) o;
INSERT INTO users (id, email, password_hash)
SELECT md5('person' || p)::uuid, 'person-' || p || '@customer.test', '' FROM generate_series(1, 600) p;
-- Three people in each, who sign in three times a day, for a year.
INSERT INTO sessions (token_hash, user_id, organization_id, created_at, expires_at)
SELECT sha256((p || '/' || d || '/' || n)::text::bytea), md5('person' || p)::uuid,
    md5('pile' || ((p - 1) / 3 + 1))::uuid, now() - d * interval '1 day',
    now() - d * interval '1 day' + interval '7 days'
FROM generate_series(1, 600) p, generate_series(0, 364) d, generate_series(1, 3) n;
INSERT INTO invitations (tenant_id, email, role, token_hash, invited_by, expires_at, created_at)
SELECT md5('pile' || o)::uuid, 'invited-' || m || '@customer-' || o || '.test', 'member',
    sha256(('invitation/' || o || '/' || m)::bytea), md5('person' || (o * 3))::uuid,
    now() - m * interval '30 days', now() - m * interval '30 days' - interval '7 days'
FROM generate_series(1, 200) o, generate_series(1, 12) m;
INSERT INTO email_tokens (token_hash, user_id, purpose, expires_at)
SELECT sha256(('reset/' || p || '/' || m)::bytea), md5('person' || p)::uuid, 'reset',
    now() - m * interval '60 days'
FROM generate_series(1, 600) p, generate_series(1, 6) m;
INSERT INTO processed_events (consumer, event_id, processed_at)
SELECT 'identity-standings', uuidv7(), now() - (n % 365) * interval '1 day'
FROM generate_series(1, 300000) n;
INSERT INTO outbox (tenant_id, type, payload, created_at, published_at)
SELECT md5('pile' || (n % 200 + 1))::uuid, 'pulse.identity.audit.recorded', '\x00',
    now() - (n % 365) * interval '1 day', now() - (n % 365) * interval '1 day'
FROM generate_series(1, 300000) n;
ANALYZE;
SQL

[ "$only" = all ] || [ "$only" = notify ] && psql -d notify <<SQL
-- Ten alerts a day for Acme, that Ada never got round to reading.
WITH n AS (
    INSERT INTO notifications (id, tenant_id, kind, data, created_at)
    SELECT uuidv7(), '$acme', 'monitor_down', '{}', now() - (d + n * 0.09) * interval '1 day'
    FROM generate_series(0, 364) d, generate_series(1, 10) n
    RETURNING id, created_at
)
INSERT INTO inbox (tenant_id, user_id, notification_id, title, body, created_at)
SELECT '$acme', '$ada', id, 'Shop is down', 'since 23:41', created_at FROM n;
-- And three alerts a day for every other organization, each with an email
-- to its owner, and an inbox item for each of its three people.
WITH n AS (
    INSERT INTO notifications (id, tenant_id, kind, data, created_at)
    SELECT uuidv7(), md5('pile' || o)::uuid, 'monitor_down', '{}', now() - (d + n * 0.3) * interval '1 day'
    FROM generate_series(1, 200) o, generate_series(0, 364) d, generate_series(1, 3) n
    RETURNING id, tenant_id, created_at
), e AS (
    INSERT INTO deliveries (id, tenant_id, notification_id, user_id, channel, address, status, created_at)
    SELECT uuidv7(), tenant_id, id, tenant_id, 'email', 'owner@customer.test', 'sent', created_at FROM n
)
INSERT INTO inbox (tenant_id, user_id, notification_id, title, body, read_at, created_at)
SELECT tenant_id, md5(tenant_id::text || p)::uuid, id, 'Shop is down', 'since 23:41', created_at, created_at
FROM n, generate_series(1, 3) p;
SQL

[ "$only" = all ] && psql -d notify <<SQL
-- Four webhooks a day for every organization, each delivered on its first try.
INSERT INTO webhook_endpoints (id, tenant_id, url, secret_sealed)
SELECT md5('endpoint' || o)::uuid, md5('pile' || o)::uuid, 'https://hooks.customer-' || o || '.test/pulse',
    's1:1:c2VhbGVk'
FROM generate_series(1, 200) o;
WITH m AS (
    INSERT INTO webhook_messages (id, tenant_id, type, body, created_at)
    SELECT uuidv7(), md5('pile' || o)::uuid, 'monitor.down', '\x7b7d',
        now() - (d + n * 0.2) * interval '1 day'
    FROM generate_series(1, 200) o, generate_series(0, 364) d, generate_series(1, 4) n
    RETURNING id, tenant_id, created_at
), d AS (
    INSERT INTO webhook_deliveries (id, tenant_id, message_id, endpoint_id, status, attempts, created_at)
    SELECT uuidv7(), m.tenant_id, m.id, e.id, 'delivered', 1, m.created_at
    FROM m JOIN webhook_endpoints e ON e.tenant_id = m.tenant_id
    RETURNING id, tenant_id, created_at
)
INSERT INTO webhook_attempts (tenant_id, delivery_id, at, status_code, took_ms)
SELECT tenant_id, id, created_at, 204, 40 FROM d;
INSERT INTO account_emails (kind, address, status, expires_at, sent_at, created_at)
SELECT 'reset_password', 'person-' || p || '@customer.test', 'sent', now() - m * interval '60 days',
    now() - m * interval '60 days', now() - m * interval '60 days'
FROM generate_series(1, 600) p, generate_series(1, 6) m;
INSERT INTO processed_events (consumer, event_id, processed_at)
SELECT 'notify-uptime', uuidv7(), now() - (n % 365) * interval '1 day' FROM generate_series(1, 400000) n;
INSERT INTO outbox (tenant_id, type, payload, created_at, published_at)
SELECT md5('pile' || (n % 200 + 1))::uuid, 'pulse.notify.usage.recorded', '\x00',
    now() - (n % 365) * interval '1 day', now() - (n % 365) * interval '1 day'
FROM generate_series(1, 300000) n;
SQL
psql -d notify -c "ANALYZE"

[ "$only" = all ] && psql -d monitor <<SQL
-- Five API requests a day with an idempotency key, for every organization.
INSERT INTO idempotency_keys (tenant_id, key, fingerprint, created_at)
SELECT md5('pile' || o)::uuid, 'deploy-' || d || '-' || n, '\x00', now() - (d + n * 0.15) * interval '1 day'
FROM generate_series(1, 200) o, generate_series(0, 364) d, generate_series(1, 5) n;
INSERT INTO processed_events (consumer, event_id, processed_at)
SELECT 'monitor-allowances', uuidv7(), now() - (n % 365) * interval '1 day'
FROM generate_series(1, 100000) n;
ANALYZE;
SQL

[ "$only" = all ] && for db in billing entitlements metering audit; do
psql -d $db <<SQL
INSERT INTO processed_events (consumer, event_id, processed_at)
SELECT '$db-events', uuidv7(), now() - (n % 365) * interval '1 day' FROM generate_series(1, 100000) n;
INSERT INTO outbox (tenant_id, type, payload, created_at, published_at)
SELECT md5('pile' || (n % 200 + 1))::uuid, 'pulse.$db.audit.recorded', '\x00',
    now() - (n % 365) * interval '1 day', now() - (n % 365) * interval '1 day'
FROM generate_series(1, 50000) n;
ANALYZE;
SQL
done

[ "$only" = all ] && psql -d billing <<SQL
INSERT INTO provider_events (event_id, received_at)
SELECT 'evt_' || o || '_' || m || '_' || n, now() - m * interval '30 days'
FROM generate_series(1, 200) o, generate_series(0, 12) m, generate_series(1, 3) n;
SQL
[ "$only" = all ] && psql -d entitlements <<SQL
INSERT INTO overrides (tenant_id, key, value, reason, granted_by, expires_at, created_at)
SELECT md5('pile' || o)::uuid, 'monitors', 100, 'a trial of more monitors', 'staff',
    now() - interval '200 days', now() - interval '230 days'
FROM generate_series(1, 200) o;
SQL
[ "$only" = all ] && psql -d metering <<SQL
-- Two years of monthly periods: the older year is closed.
INSERT INTO periods (tenant_id, start_at, end_at, plan_id, closed_at, changed_at)
SELECT md5('pile' || o)::uuid, now() - (m + 1) * interval '30 days', now() - m * interval '30 days', 'pro',
    now() - m * interval '30 days' + interval '1 hour', now()
FROM generate_series(1, 200) o, generate_series(1, 24) m;
SQL
echo "a year of Pulse: done"
