-- +goose Up
-- How fast an organization's programs may call the public API: two token
-- buckets, each a rate a second and a burst. One for each key, so one runaway
-- script can't use up the others' share, and one for all of an organization's
-- keys together, so fifty keys don't get fifty times the plan.
INSERT INTO features (key, kind, overridable, description) VALUES
    ('api_rate', 'limit', true, 'API requests a second, for all of its keys'),
    ('api_burst', 'limit', true, 'API requests at once, for all of its keys'),
    ('api_key_rate', 'limit', true, 'API requests a second, for one key'),
    ('api_key_burst', 'limit', true, 'API requests at once, for one key');

INSERT INTO grants (plan_id, key, value) VALUES
    ('none', 'api_rate', 1), ('none', 'api_burst', 10),
    ('none', 'api_key_rate', 1), ('none', 'api_key_burst', 5),
    ('starter', 'api_rate', 10), ('starter', 'api_burst', 40),
    ('starter', 'api_key_rate', 5), ('starter', 'api_key_burst', 20),
    ('pro', 'api_rate', 25), ('pro', 'api_burst', 100),
    ('pro', 'api_key_rate', 10), ('pro', 'api_key_burst', 40),
    ('business', 'api_rate', 100), ('business', 'api_burst', 400),
    ('business', 'api_key_rate', 50), ('business', 'api_key_burst', 200);

-- +goose Down
DELETE FROM grants WHERE key LIKE 'api\_%';
DELETE FROM features WHERE key LIKE 'api\_%';
