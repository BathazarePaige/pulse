-- +goose NO TRANSACTION
-- +goose Up
-- Every column a retention rule dates rows by leads an index, so a batch
-- finds its old rows without reading the whole table. These tables are live,
-- so each index is built CONCURRENTLY: writes go on while it's built. That
-- can't run inside a transaction, so this migration has none, and IF NOT
-- EXISTS makes it safe to run again after one that stopped halfway.
CREATE INDEX CONCURRENTLY IF NOT EXISTS idempotency_keys_created_at_idx ON idempotency_keys (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS processed_events_processed_at_idx ON processed_events (processed_at);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS idempotency_keys_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS processed_events_processed_at_idx;
