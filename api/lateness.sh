#!/bin/sh
# The scheduled checks that started in the last ten seconds: how many, and how
# late they started after their turn. It asks as the database's superuser, who
# sees every tenant: a tool for us, and never for a service.
docker compose exec -T postgres psql -U pulse -d monitor -c "
SELECT count(*) AS checks,
    round(avg(extract(epoch FROM started_at - due_at)), 1) AS late_avg_s,
    round(max(extract(epoch FROM started_at - due_at)), 1) AS late_max_s
FROM check_results
WHERE due_at IS NOT NULL AND started_at > now() - interval '10 seconds'"
