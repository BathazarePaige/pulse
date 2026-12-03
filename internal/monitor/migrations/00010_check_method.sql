-- +goose Up
-- How a check asked: GET, HEAD, or HEAD and then GET. Every check until
-- today was a GET.
ALTER TABLE check_results ADD COLUMN method text NOT NULL DEFAULT 'GET';

-- +goose Down
ALTER TABLE check_results DROP COLUMN method;
