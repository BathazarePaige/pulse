-- +goose Up
-- When each monitor is checked next. A scheduler reads this for every tenant
-- at once, so it's plumbing, like the outbox: no row policy, and nothing in it
-- that a customer typed. Just IDs and times.
CREATE TABLE schedule (
    monitor_id uuid PRIMARY KEY,
    tenant_id  uuid NOT NULL,
    every      interval NOT NULL,
    due_at     timestamptz NOT NULL,
    -- A row names a monitor and that monitor's own tenant, and it goes when the
    -- monitor goes.
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
);

-- The one question a scheduler asks: what's due, oldest first.
CREATE INDEX schedule_due_idx ON schedule (due_at);

-- The monitors we have already join the schedule. The owner reads every
-- tenant for this, so the row policy steps aside, and it's back right after.
ALTER TABLE monitors NO FORCE ROW LEVEL SECURITY;
INSERT INTO schedule (monitor_id, tenant_id, every, due_at)
SELECT id, tenant_id, every, now() + random() * every
FROM monitors, make_interval(secs => interval_seconds) AS every
WHERE NOT paused;
ALTER TABLE monitors FORCE ROW LEVEL SECURITY;

-- +goose Down
DROP TABLE schedule;
