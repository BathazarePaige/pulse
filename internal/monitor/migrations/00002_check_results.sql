-- +goose Up
-- One visit to a monitor's address. A row is small on purpose: a status, a
-- reason, and five durations in microseconds. The body of the answer is never
-- kept. Postgres holds the recent ones, and the long history is a job for an
-- analytics store.
CREATE TABLE check_results (
    id             uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id      uuid NOT NULL,
    monitor_id     uuid NOT NULL,
    started_at     timestamptz NOT NULL,
    up             boolean NOT NULL,
    status_code    integer NOT NULL DEFAULT 0,
    error          text NOT NULL DEFAULT '',
    remote_address text NOT NULL DEFAULT '',
    dns_us         integer NOT NULL DEFAULT 0,
    connect_us     integer NOT NULL DEFAULT 0,
    tls_us         integer NOT NULL DEFAULT 0,
    first_byte_us  integer NOT NULL DEFAULT 0,
    total_us       integer NOT NULL DEFAULT 0,
    -- A result belongs to a monitor of the same tenant, and goes when it goes.
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
);

-- "The latest checks of this monitor" is the question we ask. IDs are UUIDv7,
-- so the newest row has the highest one.
CREATE INDEX check_results_latest_idx ON check_results (tenant_id, monitor_id, id DESC);

ALTER TABLE check_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE check_results FORCE ROW LEVEL SECURITY;

CREATE POLICY tenant_isolation ON check_results
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- +goose Down
DROP TABLE check_results;
