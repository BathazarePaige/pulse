-- +goose Up
-- The turn a result is for. A check run by hand has none.
ALTER TABLE check_results ADD COLUMN due_at timestamptz;

-- One result per turn, however many times its job is delivered.
CREATE UNIQUE INDEX check_results_turn_idx ON check_results (tenant_id, monitor_id, due_at);

-- +goose Down
ALTER TABLE check_results DROP COLUMN due_at;
