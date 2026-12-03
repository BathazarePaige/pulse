-- +goose Up
-- Something happened that people should hear about: one row, however many
-- hear about it. data is what its template needs.
CREATE TABLE notifications (
    id         uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id  uuid NOT NULL,
    kind       text NOT NULL,
    data       jsonb NOT NULL,
    -- Alerts that arrive before then join this one. NULL: it's complete.
    open_until timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX notifications_open_idx ON notifications (tenant_id, kind, open_until)
    WHERE open_until IS NOT NULL;

ALTER TABLE notifications ENABLE ROW LEVEL SECURITY;
ALTER TABLE notifications FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON notifications
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- One notification, for one person, on one channel. It's sent once, or it
-- fails for good, and either way it says so.
CREATE TABLE deliveries (
    id              uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id       uuid NOT NULL,
    notification_id uuid NOT NULL REFERENCES notifications ON DELETE CASCADE,
    user_id         uuid NOT NULL,
    channel         text NOT NULL CHECK (channel IN ('email', 'inbox')),
    address         text NOT NULL, -- where an email goes, as it was when we decided
    status          text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued', 'sent', 'failed')),
    attempts        integer NOT NULL DEFAULT 0,
    error           text,
    sent_at         timestamptz,
    created_at      timestamptz NOT NULL DEFAULT now(),
    UNIQUE (notification_id, user_id, channel)
);

ALTER TABLE deliveries ENABLE ROW LEVEL SECURITY;
ALTER TABLE deliveries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON deliveries
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- When each delivery that hasn't gone yet is due. Only IDs and times, read by
-- a sender that works for every organization at once, so no row policy, like
-- monitor's schedule. Claiming one moves due_at on: that's the lease.
CREATE TABLE sends (
    delivery_id uuid PRIMARY KEY REFERENCES deliveries ON DELETE CASCADE,
    tenant_id   uuid NOT NULL,
    due_at      timestamptz NOT NULL
);

CREATE INDEX sends_due_idx ON sends (due_at);

-- +goose Down
DROP TABLE sends;
DROP TABLE deliveries;
DROP TABLE notifications;
