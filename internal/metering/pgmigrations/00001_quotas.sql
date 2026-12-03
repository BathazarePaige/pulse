-- +goose Up
-- What a plan includes, from entitlements' events: our own copy. The newest
-- word wins. Only IDs, numbers and times, read by jobs that work for every
-- organization at once, so no row policy, like monitor's schedule.
CREATE TABLE allowances (
    tenant_id       uuid PRIMARY KEY,
    plan_id         text NOT NULL,
    checks_included bigint NOT NULL,
    checks_overage  boolean NOT NULL, -- false: a hard stop at checks_included
    changed_at      timestamptz NOT NULL
);

-- Every billing period, from billing's events, with what it includes. A
-- quota resets when the period does, not when the month does.
CREATE TABLE periods (
    tenant_id       uuid NOT NULL,
    start_at        timestamptz NOT NULL,
    end_at          timestamptz NOT NULL,
    plan_id         text,
    checks_included bigint,
    checks_overage  boolean,
    -- The highest share of it we've told them about: 0, 80 or 100.
    alerted         integer NOT NULL DEFAULT 0,
    -- When its statement went out. A closed period never changes again.
    closed_at       timestamptz,
    changed_at      timestamptz NOT NULL,
    PRIMARY KEY (tenant_id, start_at)
);

CREATE INDEX periods_open_idx ON periods (end_at) WHERE closed_at IS NULL;

-- Jobs that one copy of metering does at a time, and when each is next due.
CREATE TABLE chores (
    name   text PRIMARY KEY,
    due_at timestamptz NOT NULL DEFAULT now()
);
INSERT INTO chores (name) VALUES ('quotas');

-- Every event a consumer in metering has handled, like in every service.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- And the events metering publishes, written with the change they describe.
CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

REVOKE UPDATE, DELETE ON outbox FROM metering_app;
GRANT UPDATE (published_at) ON outbox TO metering_app;

-- +goose Down
DROP TABLE outbox;
DROP TABLE processed_events;
DROP TABLE chores;
DROP TABLE periods;
DROP TABLE allowances;
