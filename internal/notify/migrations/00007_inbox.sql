-- +goose Up
-- What a person sees in Pulse itself: a notification, as a title and a body,
-- and whether they've read it.
CREATE TABLE inbox (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL,
    user_id         uuid NOT NULL,
    notification_id uuid NOT NULL REFERENCES notifications ON DELETE CASCADE,
    title           text NOT NULL,
    body            text NOT NULL,
    read_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX inbox_person_idx ON inbox (tenant_id, user_id, id DESC);

ALTER TABLE inbox ENABLE ROW LEVEL SECURITY;
ALTER TABLE inbox FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON inbox
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE inbox;
