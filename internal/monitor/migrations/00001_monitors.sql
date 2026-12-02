-- +goose Up
-- An address that an organization asked us to watch. There's no organizations
-- table in this database to point at: the tenant comes from the signed token.
CREATE TABLE monitors (
    id               uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id        uuid NOT NULL,
    name             text NOT NULL,
    url              text NOT NULL,
    interval_seconds integer NOT NULL,
    timeout_seconds  integer NOT NULL,
    -- The status code that counts as up. Zero means any 2xx.
    expected_status  integer NOT NULL DEFAULT 0,
    paused           boolean NOT NULL DEFAULT false,
    -- What the latest check found.
    status           text NOT NULL DEFAULT 'unknown' CHECK (status IN ('unknown', 'up', 'down')),
    checked_at       timestamptz,
    created_at       timestamptz NOT NULL DEFAULT now(),
    -- So a check can point at a monitor and its tenant together.
    UNIQUE (tenant_id, id)
);

ALTER TABLE monitors ENABLE ROW LEVEL SECURITY;
ALTER TABLE monitors FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON monitors
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE monitors;
