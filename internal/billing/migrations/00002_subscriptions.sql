-- +goose Up
-- What an organization pays for, and where it is in its life. One at a time:
-- a canceled subscription stays, and coming back would start a new one.
CREATE TABLE subscriptions (
    id                   uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id            uuid NOT NULL,
    price_id             text NOT NULL REFERENCES prices,
    status               text NOT NULL CHECK (status IN ('trialing', 'active', 'past_due', 'canceled')),
    current_period_start timestamptz NOT NULL,
    current_period_end   timestamptz NOT NULL,
    trial_end            timestamptz,
    -- It stops when this period ends, unless somebody takes that back.
    cancel_at_period_end boolean NOT NULL DEFAULT false,
    -- A downgrade, waiting for this period to end.
    next_price_id        text REFERENCES prices,
    created_at           timestamptz NOT NULL DEFAULT now(),
    updated_at           timestamptz NOT NULL DEFAULT now(),
    CHECK (current_period_start < current_period_end),
    -- So a charge can point at a subscription and its tenant together.
    UNIQUE (tenant_id, id)
);

CREATE UNIQUE INDEX subscriptions_current_idx ON subscriptions (tenant_id) WHERE status <> 'canceled';

ALTER TABLE subscriptions ENABLE ROW LEVEL SECURITY;
ALTER TABLE subscriptions FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON subscriptions
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- What an organization owes and hasn't been billed for yet. An invoice will
-- pick these up. A credit is a negative amount.
CREATE TABLE pending_charges (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL,
    subscription_id uuid NOT NULL,
    description     text NOT NULL,
    amount          bigint NOT NULL,
    currency        text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    created_at      timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (tenant_id, subscription_id) REFERENCES subscriptions (tenant_id, id)
);

ALTER TABLE pending_charges ENABLE ROW LEVEL SECURITY;
ALTER TABLE pending_charges FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON pending_charges
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE pending_charges;
DROP TABLE subscriptions;
