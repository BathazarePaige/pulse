#!/bin/sh
# Forty made-up organizations, each with a monitor on the target's home page,
# and six with an API that answers GET and nothing else. They're written
# straight into monitor's database, as the superuser: a prober needs nothing
# more than a monitor and its turn. An ID comes from the name, so every run
# gets the same ones.
docker compose exec -T postgres psql -q -U pulse -d monitor <<'SQL'
WITH orgs AS (
    SELECT unnest(ARRAY['pulse', 'acme', 'globex', 'initech', 'hooli']) AS org
    UNION ALL
    SELECT 'org' || lpad(n::text, 2, '0') FROM generate_series(1, 35) AS n
), pages AS (
    SELECT org, 'home' AS page, 'ok' AS path FROM orgs
    UNION ALL
    SELECT org, 'api', 'api/status' FROM orgs
    WHERE org IN ('acme', 'org05', 'org14', 'org17', 'org20', 'org30')
)
INSERT INTO monitors (tenant_id, name, url, interval_seconds, timeout_seconds)
SELECT md5('demo/' || org)::uuid, org || ' ' || page, 'http://127.0.0.1:9900/' || path, 30, 10
FROM pages;

INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT id, tenant_id, every, now() + random() * every
FROM monitors, make_interval(secs => interval_seconds) AS every;
SELECT count(DISTINCT tenant_id) AS organizations, count(*) AS monitors FROM monitors;
SQL
