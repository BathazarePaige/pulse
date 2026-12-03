-- +goose Up
-- One failed check isn't an outage: a packet gets lost, a deploy restarts a
-- server. A monitor is down after confirm_after failed checks in a row, two
-- unless its owner says otherwise. failures counts them, and failing_since is
-- when the first of them started.
ALTER TABLE monitors
    ADD COLUMN confirm_after integer NOT NULL DEFAULT 2 CHECK (confirm_after BETWEEN 1 AND 5),
    ADD COLUMN failures integer NOT NULL DEFAULT 0,
    ADD COLUMN failing_since timestamptz;

-- +goose Down
ALTER TABLE monitors DROP COLUMN confirm_after, DROP COLUMN failures, DROP COLUMN failing_since;
