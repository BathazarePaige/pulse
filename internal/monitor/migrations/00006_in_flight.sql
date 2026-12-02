-- +goose Up
-- The turn a monitor has out with the probers, and when we claimed it. A claim
-- sets both, and the turn's result clears them, so we can count what each
-- tenant has in flight.
ALTER TABLE schedule ADD COLUMN claimed_turn timestamptz, ADD COLUMN claimed_at timestamptz;

-- Only the rows with a turn out, and there are few of those.
CREATE INDEX schedule_in_flight_idx ON schedule (tenant_id) WHERE claimed_at IS NOT NULL;

-- +goose Down
ALTER TABLE schedule DROP COLUMN claimed_turn, DROP COLUMN claimed_at;
