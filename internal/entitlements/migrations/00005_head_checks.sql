-- +goose Up
-- Checks ask with HEAD, and only GET when they must. It ships off.
INSERT INTO flags (key, description, owner, remove_by)
VALUES ('head-checks', 'checks ask with HEAD before GET', 'sam@pulse.test', '2027-01-31');

-- +goose Down
DELETE FROM flags WHERE key = 'head-checks';
