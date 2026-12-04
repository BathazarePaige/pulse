-- +goose Up
-- head-checks has been on for everybody since it reached a hundred percent,
-- and the code no longer asks. The flag goes, and its history stays.
DELETE FROM flags WHERE key = 'head-checks';

-- +goose Down
INSERT INTO flags (key, description, enabled, percent, owner, remove_by)
VALUES ('head-checks', 'checks ask with HEAD before GET', true, 100, 'sam@pulse.test', '2027-01-31');
