-- +goose Up
-- The single sign-on client secret is the organization's, so it's sealed with
-- the organization's data key. The second factor's secret is a person's, so
-- it's sealed with Pulse's own. The plaintext columns stay until every row has
-- moved over, and each row has exactly one of the two.
ALTER TABLE sso_connections
    ADD COLUMN client_secret_sealed text,
    ALTER COLUMN client_secret DROP NOT NULL,
    ADD CONSTRAINT sso_connections_one_secret
        CHECK (num_nonnulls(client_secret, client_secret_sealed) = 1);

ALTER TABLE totp_secrets
    ADD COLUMN secret_sealed text,
    ALTER COLUMN secret DROP NOT NULL,
    ADD CONSTRAINT totp_secrets_one_secret CHECK (num_nonnulls(secret, secret_sealed) = 1);

-- +goose Down
ALTER TABLE totp_secrets DROP CONSTRAINT totp_secrets_one_secret, DROP COLUMN secret_sealed;
ALTER TABLE sso_connections DROP CONSTRAINT sso_connections_one_secret, DROP COLUMN client_secret_sealed;
