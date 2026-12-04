-- +goose Up
-- Every check of every monitor, a row each, as monitor ships them. Sorted the
-- way every question asks: one organization, one monitor, a range of time.
CREATE TABLE check_results (
    tenant_id     UUID,
    monitor_id    UUID,
    started_at    DateTime64(3, 'UTC'),
    id            UUID,
    up            Bool,
    status_code   UInt16,
    error         LowCardinality(String),
    dns_us        UInt32,
    connect_us    UInt32,
    tls_us        UInt32,
    first_byte_us UInt32,
    total_us      UInt32
)
ENGINE = MergeTree
PARTITION BY toYYYYMM(started_at)
ORDER BY (tenant_id, monitor_id, started_at, id)
TTL toDateTime(started_at) + INTERVAL 13 MONTH
-- A batch that comes again, with a token seen among the last 10,000, is dropped.
SETTINGS ttl_only_drop_parts = 1, non_replicated_deduplication_window = 10000;

-- Analytics reads one organization at a time: the one it names in the
-- setting it sends with the query. A query without it fails.
CREATE ROW POLICY tenant_isolation ON check_results
    USING tenant_id = toUUID(getSetting('SQL_tenant_id')) TO analytics;

-- +goose Down
DROP ROW POLICY tenant_isolation ON check_results;
DROP TABLE check_results;
