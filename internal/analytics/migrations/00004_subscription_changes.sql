-- +goose Up
-- Every change to every subscription, as billing announced it, kept for good:
-- a metric about change needs the changes, in order, from the start. It's
-- Pulse's own record, across every customer, so no row policy reads it for a
-- tenant: only staff ever see it. Sorted by customer, then time, which is the
-- order every question walks it in.
CREATE TABLE subscription_changes (
    tenant_id       UUID,
    at              DateTime64(3, 'UTC'),
    event_id        UUID,
    subscription_id UUID,
    kind            LowCardinality(String),
    status          LowCardinality(String),
    plan_id         LowCardinality(String),
    price_id        LowCardinality(String),
    every           LowCardinality(String),
    amount          Int64,
    currency        LowCardinality(String),
    mrr             Int64,
    received_at     DateTime64(3, 'UTC') DEFAULT now64(3),
    INDEX event_idx event_id TYPE bloom_filter GRANULARITY 1
)
ENGINE = MergeTree
ORDER BY (tenant_id, at, event_id);

-- +goose Down
DROP TABLE subscription_changes;
