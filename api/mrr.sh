#!/bin/sh
# The founders' Monday questions, asked of billing's own tables, as pulse, who
# sees every organization. What every subscription is worth a month today, and
# what the invoices collected, a month at a time.
docker compose exec -T postgres psql -q -U pulse -d billing <<'SQL'
\echo 'today, from what each subscription is now:'
SELECT count(*) AS paying,
    round(sum(CASE c.interval WHEN 'year' THEN round(c.amount / 12.0) ELSE c.amount END) / 100.0, 2) AS mrr
FROM (SELECT DISTINCT ON (tenant_id) * FROM subscriptions ORDER BY tenant_id, id DESC) s
JOIN catalog c ON c.id = s.price_id
WHERE s.status IN ('active', 'past_due');
\echo 'and what the invoices collected, a month at a time:'
SELECT to_char(date_trunc('month', paid_at), 'YYYY-MM') AS month, count(*) AS invoices,
    round(sum(total) / 100.0, 2) AS cash
FROM invoices WHERE status = 'paid' GROUP BY 1 ORDER BY 1;
SQL
