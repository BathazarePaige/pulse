#!/bin/sh
# Churn both ways, and trial conversion, a month at a time, straight from the
# view: customers lost of those paying at the start, recurring revenue lost
# of the opening MRR, and the trials that ended that became customers.
docker compose exec -T clickhouse clickhouse-client -u pulse --password pulse -d analytics -q "
    SELECT formatDateTime(month, '%Y-%m') AS month, customers_start AS paying, customers_lost AS lost,
        round(100 * lost / paying, 1) AS customer_churn,
        round(100 * (churn + contraction) / opening, 1) AS revenue_churn,
        trials_ended AS trials, trials_converted AS converted,
        round(100 * converted / trials, 1) AS conversion
    FROM mrr_months WHERE mrr_months.month >= toStartOfMonth(today()) - INTERVAL 9 MONTH
        AND mrr_months.month < toStartOfMonth(today()) ORDER BY mrr_months.month
    FORMAT PrettyCompactMonoBlock"
