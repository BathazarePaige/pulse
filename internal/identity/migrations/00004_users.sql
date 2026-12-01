-- +goose Up
-- A user is a person, not a tenant's row: no tenant_id, and no row policy.
CREATE TABLE users (
    id            uuid PRIMARY KEY DEFAULT uuidv7(),
    email         text NOT NULL,
    password_hash text NOT NULL,
    verified_at   timestamptz,
    created_at    timestamptz NOT NULL DEFAULT now()
);

-- Ada@Acme.test and ada@acme.test are the same person.
CREATE UNIQUE INDEX users_email_key ON users (lower(email));

-- A member with no user yet is somebody who hasn't signed up.
ALTER TABLE members ADD COLUMN user_id uuid REFERENCES users (id) ON DELETE CASCADE;
CREATE INDEX members_user_id_idx ON members (user_id);

-- +goose Down
ALTER TABLE members DROP COLUMN user_id;
DROP TABLE users;
