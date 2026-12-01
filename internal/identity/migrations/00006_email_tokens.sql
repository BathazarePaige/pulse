-- +goose Up
-- A link we email to a user. Today it confirms an address, and a password reset
-- will use the same table. Hashed like a session token, and good for one use.
CREATE TABLE email_tokens (
    token_hash bytea PRIMARY KEY,
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    purpose    text NOT NULL CHECK (purpose IN ('verify', 'reset')),
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE email_tokens;
