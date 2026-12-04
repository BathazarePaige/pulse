-- +goose Up
-- Erasing an organization: analytics may delete its checks and their
-- rollups. A delete marks the rows, every query stops seeing them at once,
-- and the next merge drops them from disk.
GRANT ALTER DELETE ON analytics.* TO analytics;

-- +goose Down
REVOKE ALTER DELETE ON analytics.* FROM analytics;
