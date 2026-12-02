-- +goose Up
-- What a plan can unlock. A limit is a number, and a feature is on or off.
-- It's the same for every organization, so there's no tenant here, and only
-- a migration may change it.
CREATE TABLE features (
    key         text PRIMARY KEY,
    kind        text NOT NULL CHECK (kind IN ('limit', 'feature')),
    -- Whether staff may give one organization a value of its own.
    overridable boolean NOT NULL,
    description text NOT NULL
);

-- What each plan grants, for every key. A plan is billing's ID for it, and
-- none is for an organization without a live subscription.
CREATE TABLE grants (
    plan_id text NOT NULL,
    key     text NOT NULL REFERENCES features,
    -- The limit, or 1 for a feature that's on, and 0 for one that's off.
    value   bigint NOT NULL CHECK (value >= 0),
    PRIMARY KEY (plan_id, key)
);

INSERT INTO features (key, kind, overridable, description) VALUES
    ('monitors', 'limit', true, 'monitors an organization may have'),
    ('min_interval_seconds', 'limit', true, 'the shortest time between two checks'),
    ('members', 'limit', true, 'people on the team'),
    ('checks_in_flight', 'limit', false, 'its checks that may run at once'),
    ('sso', 'feature', true, 'single sign-on');

INSERT INTO grants (plan_id, key, value) VALUES
    ('none', 'monitors', 0), ('none', 'min_interval_seconds', 86400), ('none', 'members', 0),
    ('none', 'checks_in_flight', 0), ('none', 'sso', 0),
    ('starter', 'monitors', 5), ('starter', 'min_interval_seconds', 300), ('starter', 'members', 3),
    ('starter', 'checks_in_flight', 4), ('starter', 'sso', 0),
    ('pro', 'monitors', 50), ('pro', 'min_interval_seconds', 60), ('pro', 'members', 10),
    ('pro', 'checks_in_flight', 12), ('pro', 'sso', 0),
    ('business', 'monitors', 500), ('business', 'min_interval_seconds', 30), ('business', 'members', 100),
    ('business', 'checks_in_flight', 24), ('business', 'sso', 1);

-- The service reads the catalog, and that's all it may do.
REVOKE INSERT, UPDATE, DELETE ON features, grants FROM entitlements_app;

-- +goose Down
DROP TABLE grants;
DROP TABLE features;
