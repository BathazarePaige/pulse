-- +goose Up
-- A turn we didn't check, because the organization's checks for the period
-- were used up. It's kept like a result, so a gap in the list explains itself.
ALTER TABLE check_results ADD COLUMN skipped boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE check_results DROP COLUMN skipped;
