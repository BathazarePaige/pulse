-- +goose Up
-- What a billing period includes, and what happens past it. Starter stops at
-- its checks. Pro and Business keep checking, and the checks over are billed:
-- what they cost is billing's business, in its catalog.
INSERT INTO features (key, kind, overridable, description) VALUES
    ('checks_per_period', 'limit', true, 'checks included in a billing period'),
    ('checks_overage', 'feature', false, 'checks past the included ones run, and are billed');

INSERT INTO grants (plan_id, key, value) VALUES
    ('none', 'checks_per_period', 0), ('none', 'checks_overage', 0),
    ('starter', 'checks_per_period', 25000), ('starter', 'checks_overage', 0),
    ('pro', 'checks_per_period', 1000000), ('pro', 'checks_overage', 1),
    ('business', 'checks_per_period', 10000000), ('business', 'checks_overage', 1);

-- +goose Down
DELETE FROM grants WHERE key IN ('checks_per_period', 'checks_overage');
DELETE FROM features WHERE key IN ('checks_per_period', 'checks_overage');
