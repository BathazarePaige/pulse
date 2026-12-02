-- +goose Up
-- A value of one organization's own, for one key, that staff gave it: the
-- deal sales made. It counts until it expires, and then it simply stops
-- counting. Nothing has to come along and delete it.
CREATE TABLE overrides (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    key        text NOT NULL REFERENCES features,
    value      bigint NOT NULL CHECK (value >= 0),
    reason     text NOT NULL CHECK (reason <> ''),
    granted_by text NOT NULL,
    expires_at timestamptz NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, key)
);

ALTER TABLE overrides ENABLE ROW LEVEL SECURITY;
ALTER TABLE overrides FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON overrides
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE overrides;
