-- +goose Up
-- Every check, rolled up per hour and per day as it arrives. A row holds
-- states, not answers: how many checks, how many were up, and a sketch of the
-- latencies. States from any number of rows merge into the answer for all of
-- them, so a range of any length is read from them, and a percentile is right.
CREATE TABLE checks_hourly (
    tenant_id  UUID,
    monitor_id UUID,
    hour       DateTime('UTC'),
    checks     SimpleAggregateFunction(sum, UInt64),
    up_checks  SimpleAggregateFunction(sum, UInt64),
    latency    AggregateFunction(quantilesDD(0.01, 0.5, 0.95, 0.99), UInt32)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(hour)
ORDER BY (tenant_id, monitor_id, hour)
TTL hour + INTERVAL 25 MONTH
SETTINGS ttl_only_drop_parts = 1, non_replicated_deduplication_window = 10000;

CREATE TABLE checks_daily (
    tenant_id  UUID,
    monitor_id UUID,
    day        Date,
    checks     SimpleAggregateFunction(sum, UInt64),
    up_checks  SimpleAggregateFunction(sum, UInt64),
    latency    AggregateFunction(quantilesDD(0.01, 0.5, 0.95, 0.99), UInt32)
)
ENGINE = AggregatingMergeTree
PARTITION BY toYYYYMM(day)
ORDER BY (tenant_id, monitor_id, day)
TTL day + INTERVAL 25 MONTH
SETTINGS ttl_only_drop_parts = 1, non_replicated_deduplication_window = 10000;

-- The triggers: every insert into check_results adds its rows' states here.
-- They run as pulse, who owns the tables, so the row policy doesn't hide
-- the rows they roll up. Latency is only of checks that were up: a timeout
-- isn't a speed.
CREATE MATERIALIZED VIEW checks_hourly_mv TO checks_hourly
DEFINER = pulse SQL SECURITY DEFINER AS
SELECT tenant_id, monitor_id, toStartOfHour(started_at) AS hour,
    count() AS checks, countIf(up) AS up_checks,
    quantilesDDStateIf(0.01, 0.5, 0.95, 0.99)(total_us, up) AS latency
FROM check_results
GROUP BY tenant_id, monitor_id, hour;

CREATE MATERIALIZED VIEW checks_daily_mv TO checks_daily
DEFINER = pulse SQL SECURITY DEFINER AS
SELECT tenant_id, monitor_id, toDate(started_at) AS day,
    count() AS checks, countIf(up) AS up_checks,
    quantilesDDStateIf(0.01, 0.5, 0.95, 0.99)(total_us, up) AS latency
FROM check_results
GROUP BY tenant_id, monitor_id, day;

CREATE ROW POLICY tenant_isolation ON checks_hourly
    USING tenant_id = toUUID(getSetting('SQL_tenant_id')) TO analytics;
CREATE ROW POLICY tenant_isolation ON checks_daily
    USING tenant_id = toUUID(getSetting('SQL_tenant_id')) TO analytics;

-- +goose Down
DROP ROW POLICY tenant_isolation ON checks_daily;
DROP ROW POLICY tenant_isolation ON checks_hourly;
DROP VIEW checks_daily_mv;
DROP VIEW checks_hourly_mv;
DROP TABLE checks_daily;
DROP TABLE checks_hourly;
