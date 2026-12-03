-- +goose Up
-- The last step of moving the secrets over: the plaintext columns go. It
-- refuses while any row still has a secret in plaintext, so it can't lose one.
ALTER TABLE sso_connections NO FORCE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM sso_connections WHERE client_secret IS NOT NULL)
        OR EXISTS (SELECT 1 FROM totp_secrets WHERE secret IS NOT NULL) THEN
        RAISE EXCEPTION 'some secrets are still in plaintext: seal them first';
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE sso_connections FORCE ROW LEVEL SECURITY;
ALTER TABLE sso_connections DROP COLUMN client_secret, ALTER COLUMN client_secret_sealed SET NOT NULL;
ALTER TABLE totp_secrets DROP COLUMN secret, ALTER COLUMN secret_sealed SET NOT NULL;

-- +goose Down
ALTER TABLE totp_secrets
    ALTER COLUMN secret_sealed DROP NOT NULL,
    ADD COLUMN secret text,
    ADD CONSTRAINT totp_secrets_one_secret CHECK (num_nonnulls(secret, secret_sealed) = 1);
ALTER TABLE sso_connections
    ALTER COLUMN client_secret_sealed DROP NOT NULL,
    ADD COLUMN client_secret text,
    ADD CONSTRAINT sso_connections_one_secret
        CHECK (num_nonnulls(client_secret, client_secret_sealed) = 1);
