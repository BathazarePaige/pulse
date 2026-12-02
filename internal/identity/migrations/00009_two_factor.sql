-- +goose Up
-- A user's second factor: the secret that their authenticator app and we share.
-- It belongs to the user, like a password, so there's no tenant here.
-- The secret is stored as it is for now. Encrypting columns like this one is
-- a later episode's job.
CREATE TABLE totp_secrets (
    user_id      uuid PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    secret       text NOT NULL,
    -- Set by the first code that's right. Until then the secret doesn't count.
    confirmed_at timestamptz,
    -- The thirty-second step of the last code we accepted. A code works once.
    last_step    bigint NOT NULL DEFAULT 0,
    created_at   timestamptz NOT NULL DEFAULT now()
);

-- For the day the phone is gone. We keep a SHA-256, like for every token, and
-- using a code deletes its row.
CREATE TABLE recovery_codes (
    code_hash bytea PRIMARY KEY,
    user_id   uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE
);
CREATE INDEX recovery_codes_user_id_idx ON recovery_codes (user_id);

-- +goose Down
DROP TABLE recovery_codes;
DROP TABLE totp_secrets;
