-- +goose Up
-- What usage over a plan's allowance costs: catalog, like prices. An amount
-- buys per units, and every block that's started is a whole one. A plan
-- with no row here never pays for usage.
CREATE TABLE meter_prices (
    id         text PRIMARY KEY,
    plan_id    text NOT NULL REFERENCES plans,
    meter      text NOT NULL,
    per        bigint NOT NULL CHECK (per > 0),
    amount     bigint NOT NULL CHECK (amount >= 0),
    currency   text NOT NULL CHECK (currency ~ '^[A-Z]{3}$'),
    active     boolean NOT NULL DEFAULT true,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE UNIQUE INDEX meter_prices_on_offer_idx ON meter_prices (plan_id, meter, currency) WHERE active;

INSERT INTO meter_prices (id, plan_id, meter, per, amount, currency) VALUES
    ('pro-checks-2026', 'pro', 'checks', 1000, 20, 'USD'),
    ('business-checks-2026', 'business', 'checks', 1000, 10, 'USD');

REVOKE INSERT, UPDATE, DELETE ON meter_prices FROM billing_app;

-- +goose Down
DROP TABLE meter_prices;
