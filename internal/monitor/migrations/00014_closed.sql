-- +goose Up
-- Whether the organization is closed, from a step of its offboarding. A closed
-- organization's monitors stay off the schedule, whatever billing says.
ALTER TABLE standings ADD COLUMN closed boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE standings DROP COLUMN closed;
