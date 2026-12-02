-- +goose Up
-- Billing's word on each organization: suspended for an unpaid invoice, or
-- not. Billing decides it, and identity keeps a copy, so every session lookup
-- can say so. changed_at is when billing said it, and the newest word wins.
CREATE TABLE standings (
    organization_id uuid PRIMARY KEY REFERENCES organizations ON DELETE CASCADE,
    suspended       boolean NOT NULL,
    changed_at      timestamptz NOT NULL
);

-- Every event a consumer in identity has handled, like in every other service.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- +goose Down
DROP TABLE processed_events;
DROP TABLE standings;
