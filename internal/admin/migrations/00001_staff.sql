-- +goose Up
-- Pulse's own staff: who they are, their one role, when they last signed in,
-- and whether they're still with us. There's no password: they sign in through
-- the company's identity provider, so leaving the company ends Pulse too.
CREATE TABLE staff (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    email        text NOT NULL,
    name         text NOT NULL,
    role         text NOT NULL CHECK (role IN ('support', 'billing', 'engineer', 'lead')),
    signed_in_at timestamptz,
    left_at      timestamptz,
    created_at   timestamptz NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX staff_email_key ON staff (lower(email));

-- A staff session is a cookie on admin's own address. We keep its hash.
CREATE TABLE sessions (
    token_hash bytea PRIMARY KEY,
    staff_id   uuid NOT NULL REFERENCES staff (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE sessions;
DROP TABLE staff;
