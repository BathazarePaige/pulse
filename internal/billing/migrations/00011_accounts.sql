-- +goose Up
-- An organization's customer at the payment provider is opened while it's set
-- up, before anybody has given us a card. So a customer can have no way to pay yet.
ALTER TABLE customers ALTER COLUMN method_id DROP NOT NULL;

-- +goose Down
DELETE FROM customers WHERE method_id IS NULL;
ALTER TABLE customers ALTER COLUMN method_id SET NOT NULL;
