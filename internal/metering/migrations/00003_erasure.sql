-- +goose Up
-- Erasing an organization: metering may delete its usage. A delete marks the
-- rows, every query stops seeing them at once, and the next merge drops them
-- from disk.
GRANT ALTER DELETE ON pulse.usage_events TO metering;
GRANT ALTER DELETE ON pulse.usage_hourly TO metering;

-- +goose Down
REVOKE ALTER DELETE ON pulse.usage_hourly FROM metering;
REVOKE ALTER DELETE ON pulse.usage_events FROM metering;
