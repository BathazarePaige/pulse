-- +goose Up
-- How many tries at an invoice have failed. Each failure is told once: a try
-- that's counted already isn't told again.
ALTER TABLE invoices ADD COLUMN attempts integer NOT NULL DEFAULT 0;

-- When billing suspended the organization for an unpaid invoice. Billing
-- decides it, and tells the other services with an event.
ALTER TABLE subscriptions ADD COLUMN suspended_at timestamptz;

-- +goose Down
ALTER TABLE subscriptions DROP COLUMN suspended_at;
ALTER TABLE invoices DROP COLUMN attempts;
