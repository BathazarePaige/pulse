-- +goose Up
-- The last step of moving the secrets over: the plaintext columns go. It
-- refuses while any row still has a secret in plaintext, so it can't lose one.
ALTER TABLE webhook_endpoints NO FORCE ROW LEVEL SECURITY;
-- +goose StatementBegin
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM webhook_endpoints WHERE secret IS NOT NULL OR old_secret IS NOT NULL) THEN
        RAISE EXCEPTION 'some webhook secrets are still in plaintext: seal them first';
    END IF;
END
$$;
-- +goose StatementEnd
ALTER TABLE webhook_endpoints FORCE ROW LEVEL SECURITY;
ALTER TABLE webhook_endpoints
    DROP COLUMN secret,
    DROP COLUMN old_secret,
    ALTER COLUMN secret_sealed SET NOT NULL;

-- +goose Down
ALTER TABLE webhook_endpoints
    ALTER COLUMN secret_sealed DROP NOT NULL,
    ADD COLUMN old_secret text,
    ADD COLUMN secret text,
    ADD CONSTRAINT webhook_endpoints_one_secret CHECK (num_nonnulls(secret, secret_sealed) = 1);
