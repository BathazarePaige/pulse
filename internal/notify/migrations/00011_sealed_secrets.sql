-- +goose Up
-- Webhook secrets, sealed with the organization's own data key. The plaintext
-- columns stay until every row has moved over: the code reads both, and
-- writes only the sealed one, so each row has exactly one of the two.
ALTER TABLE webhook_endpoints
    ADD COLUMN secret_sealed text,
    ADD COLUMN old_secret_sealed text,
    ALTER COLUMN secret DROP NOT NULL,
    ADD CONSTRAINT webhook_endpoints_one_secret CHECK (num_nonnulls(secret, secret_sealed) = 1);

-- +goose Down
ALTER TABLE webhook_endpoints
    DROP CONSTRAINT webhook_endpoints_one_secret,
    DROP COLUMN old_secret_sealed,
    DROP COLUMN secret_sealed;
