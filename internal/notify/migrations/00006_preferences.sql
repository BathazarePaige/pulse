-- +goose Up
-- What a person turned off, or on again: one topic, on one channel. No row
-- means the default, which is on.
CREATE TABLE preferences (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    user_id    uuid NOT NULL,
    topic      text NOT NULL,
    channel    text NOT NULL CHECK (channel IN ('email', 'inbox')),
    enabled    boolean NOT NULL,
    changed_at timestamptz NOT NULL DEFAULT now(),
    UNIQUE (tenant_id, user_id, topic, channel)
);

ALTER TABLE preferences ENABLE ROW LEVEL SECURITY;
ALTER TABLE preferences FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON preferences
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE preferences;
