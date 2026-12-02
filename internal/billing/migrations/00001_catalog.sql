-- +goose Up
-- The catalog: what Pulse sells, and what it costs. It's the same for every
-- organization, so it has no tenant, and only a migration may change it.
CREATE TABLE plans (
    id   text PRIMARY KEY,
    name text NOT NULL,
    -- Higher is more. Moving up a rank happens at once.
    rank integer NOT NULL UNIQUE
);

-- A price is never edited once somebody pays it. A new price is a new row,
-- and the subscriptions on the old one keep it.
CREATE TABLE prices (
    id         text PRIMARY KEY,
    plan_id    text NOT NULL REFERENCES plans,
    interval   text NOT NULL CHECK (interval IN ('month', 'year')),
    -- In minor units, cents for USD. Never a float.
    amount     bigint NOT NULL CHECK (amount >= 0),
    currency   text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    -- Offered to new customers. An old price stays, for those who have it.
    active     boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One price on offer per plan, interval and currency.
CREATE UNIQUE INDEX prices_on_offer_idx ON prices (plan_id, interval, currency) WHERE active;

INSERT INTO plans (id, name, rank) VALUES
    ('starter', 'Starter', 1),
    ('pro', 'Pro', 2),
    ('business', 'Business', 3);

INSERT INTO prices (id, plan_id, interval, amount, currency) VALUES
    ('starter-monthly-2026', 'starter', 'month', 900, 'USD'),
    ('starter-yearly-2026', 'starter', 'year', 9000, 'USD'),
    ('pro-monthly-2026', 'pro', 'month', 2900, 'USD'),
    ('pro-yearly-2026', 'pro', 'year', 29000, 'USD'),
    ('business-monthly-2026', 'business', 'month', 9900, 'USD'),
    ('business-yearly-2026', 'business', 'year', 99000, 'USD');

-- Every price with the plan it's for: what the service reads.
CREATE VIEW catalog AS
SELECT prices.id, prices.plan_id, plans.name AS plan_name, plans.rank, prices.interval,
    prices.amount, prices.currency, prices.active
FROM prices JOIN plans ON plans.id = prices.plan_id;

-- The service reads the catalog, and that's all it may do.
REVOKE INSERT, UPDATE, DELETE ON plans, prices FROM billing_app;

-- +goose Down
DROP VIEW catalog;
DROP TABLE prices;
DROP TABLE plans;
