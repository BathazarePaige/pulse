-- +goose Up
-- Every event from the payment provider that we've acted on, kept in the same
-- transaction as what it did. Only the provider's IDs, so it has no tenant:
-- the service may add a row, and never change one.
CREATE TABLE provider_events (
    event_id    text PRIMARY KEY,
    received_at timestamptz NOT NULL DEFAULT now()
);
REVOKE UPDATE, DELETE ON provider_events FROM billing_app;

-- +goose Down
DROP TABLE provider_events;
