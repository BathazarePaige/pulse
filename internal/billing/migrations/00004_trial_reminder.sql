-- +goose Up
-- When we told the organization that its trial ends soon. Once is enough.
ALTER TABLE subscriptions ADD COLUMN trial_reminded_at timestamptz;

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN trial_reminded_at;
