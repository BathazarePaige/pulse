-- +goose Up
-- How many checks each tenant may have in flight at once, from the
-- entitlements service's events. It's plumbing, like the schedule: an ID, a
-- number and a time, and no row policy. The newest word wins.
CREATE TABLE allowances (
    tenant_id        uuid PRIMARY KEY,
    checks_in_flight integer NOT NULL,
    changed_at       timestamptz NOT NULL
);

-- +goose Down
DROP TABLE allowances;
