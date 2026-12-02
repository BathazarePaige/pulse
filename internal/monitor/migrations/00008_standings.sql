-- +goose Up
-- Billing's word on each organization: suspended for an unpaid invoice, or
-- not, and when billing said so. The newest word wins. Like the schedule,
-- it's plumbing: IDs, a flag and a time, and no row policy.
CREATE TABLE standings (
    tenant_id  uuid PRIMARY KEY,
    suspended  boolean NOT NULL,
    changed_at timestamptz NOT NULL
);

-- Every event a consumer in monitor has handled, like in every other service.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- +goose Down
DROP TABLE processed_events;
DROP TABLE standings;
