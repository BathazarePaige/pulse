-- +goose Up
-- An access is a member of staff working inside an organization: why, with
-- which permissions, and until when. It ends when they say so, or when its
-- time runs out, whichever comes first.
CREATE TABLE accesses (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    staff_id        uuid NOT NULL REFERENCES staff (id),
    organization_id uuid NOT NULL,
    reason          text NOT NULL CHECK (reason <> ''),
    permissions     text[] NOT NULL,
    started_at      timestamptz NOT NULL DEFAULT now(),
    until           timestamptz NOT NULL,
    ended_at        timestamptz
);
CREATE INDEX accesses_open ON accesses (until) WHERE ended_at IS NULL;

-- Nothing here is ever deleted by the service: an access is history.
REVOKE DELETE, TRUNCATE ON accesses FROM admin_app;

-- +goose Down
DROP TABLE accesses;
