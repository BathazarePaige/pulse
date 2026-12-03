-- +goose Up
-- Usage added up per hour. A merge folds rows with the same key into one, and
-- adds up their quantity: SummingMergeTree.
CREATE TABLE usage_hourly (
    tenant_id UUID,
    meter     LowCardinality(String),
    hour      DateTime('UTC'),
    quantity  UInt64
)
ENGINE = SummingMergeTree
PARTITION BY toYYYYMM(hour)
ORDER BY (tenant_id, meter, hour);

-- A trigger on every insert into usage_events: it adds up the rows of that
-- insert per hour, and writes the totals into usage_hourly.
CREATE MATERIALIZED VIEW usage_hourly_mv TO usage_hourly AS
SELECT tenant_id, meter, toStartOfHour(at) AS hour, sum(quantity) AS quantity
FROM usage_events
GROUP BY tenant_id, meter, hour;

-- Rows that were there before the trigger never pass through it, so they're
-- added once, here. Metering is stopped while this runs.
INSERT INTO usage_hourly
SELECT tenant_id, meter, toStartOfHour(at) AS hour, sum(quantity) AS quantity
FROM usage_events
GROUP BY tenant_id, meter, hour;

-- Metering reads one organization's totals at a time: the one it names in
-- the setting it sends with the query. A query without it fails.
CREATE ROW POLICY tenant_isolation ON usage_hourly
    USING tenant_id = toUUID(getSetting('SQL_tenant_id')) TO metering;

-- +goose Down
DROP ROW POLICY tenant_isolation ON usage_hourly;
DROP VIEW usage_hourly_mv;
DROP TABLE usage_hourly;
