#!/bin/sh
# Lateness per tenant: the scheduled checks that started in the last minute,
# how many, and how late after their turn. A tenant is shown by how many
# monitors it has: its name lives in identity's database, not this one.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT s.monitors, count(*) AS checks,
    round(avg(extract(epoch FROM c.started_at - c.due_at)), 1) AS late_avg_s,
    round(max(extract(epoch FROM c.started_at - c.due_at)), 1) AS late_max_s
FROM check_results c
JOIN (SELECT tenant_id, count(*) AS monitors FROM schedule GROUP BY tenant_id) s USING (tenant_id)
WHERE c.due_at IS NOT NULL AND c.started_at > now() - interval '1 minute'
GROUP BY c.tenant_id, s.monitors ORDER BY s.monitors"
