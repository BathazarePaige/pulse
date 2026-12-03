-- +goose Up
-- Feature flags: whether a code path runs, and for whom. They're Pulse's own,
-- not any tenant's, so there's no tenant_id and no row policy. A migration
-- adds a flag with the code that reads it, and takes it out again.
CREATE SEQUENCE flag_versions;

CREATE TABLE flags (
    key         text PRIMARY KEY,
    description text NOT NULL,
    -- Off is off for everybody: the kill switch.
    enabled     boolean NOT NULL DEFAULT false,
    percent     integer NOT NULL DEFAULT 0 CHECK (percent BETWEEN 0 AND 100),
    always_on   uuid[] NOT NULL DEFAULT '{}',
    always_off  uuid[] NOT NULL DEFAULT '{}',
    -- Somebody is on the hook to take it out, by a date.
    owner       text NOT NULL,
    remove_by   date NOT NULL,
    -- Every change takes the next number, so a newer flag always wins.
    version     bigint NOT NULL DEFAULT nextval('flag_versions')
);

-- Every change to a flag: who, when, from what, to what, and why.
CREATE TABLE flag_changes (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    key        text NOT NULL,
    version    bigint NOT NULL,
    changed_by text NOT NULL,
    reason     text NOT NULL CHECK (reason <> ''),
    before     jsonb NOT NULL,
    after      jsonb NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now()
);

-- The service changes a flag, and never adds or removes one. And nobody
-- rewrites the record of a change.
REVOKE INSERT, DELETE ON flags FROM entitlements_app;
REVOKE UPDATE, DELETE ON flag_changes FROM entitlements_app;
GRANT USAGE ON SEQUENCE flag_versions TO entitlements_app;

-- +goose Down
DROP TABLE flag_changes;
DROP TABLE flags;
DROP SEQUENCE flag_versions;
