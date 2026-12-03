-- +goose Up
-- Every unit of usage, a row each: who used what, how much, and when. It's
-- what the bill is made from, so a row is only ever added, never changed.
CREATE TABLE usage_events (
    tenant_id   UUID,
    meter       LowCardinality(String),
    at          DateTime('UTC'),
    id          UUID,
    quantity    UInt32,
    received_at DateTime('UTC') DEFAULT now()
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(at)
ORDER BY (tenant_id, meter, at, id)
TTL at + INTERVAL 13 MONTH
SETTINGS ttl_only_drop_parts = 1;

-- +goose Down
DROP TABLE usage_events;
