-- +goose Up
-- Each change, beside the one before it for the same customer: what it was
-- worth before, and which of the five movements it is.
CREATE VIEW mrr_changes AS
SELECT tenant_id, at, event_id, kind, status, mrr,
    lagInFrame(mrr, 1, 0) OVER before AS was,
    lagInFrame(status, 1, '') OVER before AS was_status,
    max(mrr) OVER earlier AS paid_before,
    mrr - was AS delta,
    multiIf(kind = 'standing' AND was = 0, 'standing',
        was = 0 AND mrr > 0, if(paid_before > 0, 'reactivation', 'new'),
        was > 0 AND mrr = 0, 'churn',
        mrr > was, 'expansion',
        mrr < was, 'contraction', 'none') AS movement
FROM subscription_changes
WINDOW before AS (PARTITION BY tenant_id ORDER BY at, event_id
        ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW),
    earlier AS (PARTITION BY tenant_id ORDER BY at, event_id
        ROWS BETWEEN UNBOUNDED PRECEDING AND 1 PRECEDING);

-- A month at a time: the bridge from the opening MRR to the closing one, the
-- customers lost, and the trials that ended.
CREATE VIEW mrr_months AS
SELECT month,
    sum(net) OVER months - net AS opening,
    new, expansion, contraction, churn, reactivation, standing,
    sum(net) OVER months AS closing,
    toInt32(sum(gained - lost) OVER months - gained + lost) AS customers_start,
    toInt32(lost) AS customers_lost,
    toInt32(sum(gained - lost) OVER months) AS customers,
    toInt32(trials_ended) AS trials_ended, toInt32(trials_converted) AS trials_converted
FROM (
    SELECT toStartOfMonth(at) AS month,
        sum(delta) AS net,
        sumIf(delta, movement = 'new') AS new,
        sumIf(delta, movement = 'expansion') AS expansion,
        sumIf(-delta, movement = 'contraction') AS contraction,
        sumIf(-delta, movement = 'churn') AS churn,
        sumIf(delta, movement = 'reactivation') AS reactivation,
        sumIf(delta, movement = 'standing') AS standing,
        countIf(movement IN ('new', 'reactivation') OR movement = 'standing' AND mrr > 0) AS gained,
        countIf(movement = 'churn') AS lost,
        countIf(was_status = 'trialing' AND status != 'trialing') AS trials_ended,
        countIf(was_status = 'trialing' AND status IN ('active', 'past_due')) AS trials_converted
    FROM mrr_changes
    GROUP BY month
)
WINDOW months AS (ORDER BY month ROWS BETWEEN UNBOUNDED PRECEDING AND CURRENT ROW);

-- +goose Down
DROP VIEW mrr_months;
DROP VIEW mrr_changes;
