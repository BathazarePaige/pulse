-- +goose Up
-- How far back an organization's reports may look, in days. The checks are
-- kept longer than any plan's window, so an upgrade, or an override, opens
-- the older ones at once.
INSERT INTO features (key, kind, overridable, description) VALUES
    ('history_days', 'limit', true, 'days of check history a report may look back on');

INSERT INTO grants (plan_id, key, value) VALUES
    ('none', 'history_days', 30), ('starter', 'history_days', 30),
    ('pro', 'history_days', 365), ('business', 'history_days', 730);

-- +goose Down
DELETE FROM grants WHERE key = 'history_days';
DELETE FROM features WHERE key = 'history_days';
