-- +goose NO TRANSACTION
-- +goose Up
-- Every column a retention rule dates rows by leads an index, so a batch
-- finds its old rows without reading the whole table. These tables are live,
-- so each index is built CONCURRENTLY: writes go on while it's built. That
-- can't run inside a transaction, so this migration has none, and IF NOT
-- EXISTS makes it safe to run again after one that stopped halfway.
CREATE INDEX CONCURRENTLY IF NOT EXISTS inbox_created_at_idx ON inbox (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS deliveries_created_at_idx ON deliveries (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS notifications_created_at_idx ON notifications (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS webhook_attempts_at_idx ON webhook_attempts (at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS webhook_deliveries_created_at_idx ON webhook_deliveries (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS webhook_messages_created_at_idx ON webhook_messages (created_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS account_emails_expires_at_idx ON account_emails (expires_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS processed_events_processed_at_idx ON processed_events (processed_at);
CREATE INDEX CONCURRENTLY IF NOT EXISTS outbox_published_at_idx ON outbox (published_at);

-- Deleting a notification makes Postgres look for its inbox items, and a
-- delivery for its attempts, by these columns: without an index, that's the
-- whole child table read once for every row deleted.
CREATE INDEX CONCURRENTLY IF NOT EXISTS inbox_notification_id_idx ON inbox (notification_id);
CREATE INDEX CONCURRENTLY IF NOT EXISTS webhook_attempts_delivery_id_idx ON webhook_attempts (delivery_id);

-- +goose Down
DROP INDEX CONCURRENTLY IF EXISTS webhook_attempts_delivery_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS inbox_notification_id_idx;
DROP INDEX CONCURRENTLY IF EXISTS inbox_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS deliveries_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS notifications_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS webhook_attempts_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS webhook_deliveries_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS webhook_messages_created_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS account_emails_expires_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS processed_events_processed_at_idx;
DROP INDEX CONCURRENTLY IF EXISTS outbox_published_at_idx;
