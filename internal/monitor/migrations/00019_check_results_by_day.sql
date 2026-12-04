-- +goose NO TRANSACTION
-- +goose Up
-- check_results becomes a table partitioned by day, so old checks go a day
-- at a time: a DROP of a whole partition, no dead rows, and the space back at
-- once. A partitioned table's unique keys must hold its partition key, and
-- the turn is unique, so the key is due_at: a check run by hand is due when
-- it starts. A live table this size can't be locked while it's copied, so
-- this goes in three steps.

-- 1. The new table, with a partition for every day that has checks, a week
-- back at least, and the week ahead. The owner reads past its own policy,
-- for the copy only.
CREATE TABLE check_results_by_day (
    id             uuid NOT NULL DEFAULT uuidv7(),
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
    due_at         timestamptz,
    method         text NOT NULL DEFAULT 'GET',
    skipped        boolean NOT NULL DEFAULT false,
    PRIMARY KEY (id, due_at),
    FOREIGN KEY (tenant_id, monitor_id) REFERENCES monitors (tenant_id, id) ON DELETE CASCADE
) PARTITION BY RANGE (due_at);
CREATE UNIQUE INDEX check_results_due_idx ON check_results_by_day (tenant_id, monitor_id, due_at);
CREATE INDEX check_results_newest_idx ON check_results_by_day (tenant_id, monitor_id, id DESC);
ALTER TABLE check_results NO FORCE ROW LEVEL SECURITY;

-- +goose StatementBegin
DO $$
DECLARE
    first date := least(current_date - 7,
        (SELECT min(coalesce(due_at, started_at))::date FROM check_results));
BEGIN
    FOR day IN 0..(current_date + 7 - first) LOOP
        EXECUTE format('CREATE TABLE %I PARTITION OF check_results_by_day FOR VALUES FROM (%L) TO (%L)',
            'check_results_' || to_char(first + day, 'YYYYMMDD'), first + day, first + day + 1);
    END LOOP;
END
$$;
-- +goose StatementEnd

-- 2. The copy, fifty thousand rows a transaction, while checks go on being
-- written. Nothing is locked but the rows being read.
-- +goose StatementBegin
DO $$
DECLARE
    last uuid := '00000000-0000-0000-0000-000000000000';
    n    int;
BEGIN
    LOOP
        WITH page AS (
            INSERT INTO check_results_by_day
            SELECT id, tenant_id, monitor_id, started_at, up, status_code, error, remote_address,
                dns_us, connect_us, tls_us, first_byte_us, total_us, coalesce(due_at, started_at),
                method, skipped
            FROM check_results WHERE id > last ORDER BY id LIMIT 50000
            RETURNING id)
        SELECT count(*), (SELECT id FROM page ORDER BY id DESC LIMIT 1) INTO n, last FROM page;
        COMMIT;
        EXIT WHEN n < 50000;
    END LOOP;
END
$$;
-- +goose StatementEnd

-- 3. The swap, in one short transaction. Writes wait for it, reads don't.
-- The last ten minutes are copied again, for a check that committed late,
-- and what's there already is skipped.
-- +goose StatementBegin
BEGIN;
LOCK TABLE check_results IN EXCLUSIVE MODE;
INSERT INTO check_results_by_day
SELECT id, tenant_id, monitor_id, started_at, up, status_code, error, remote_address,
    dns_us, connect_us, tls_us, first_byte_us, total_us, coalesce(due_at, started_at), method, skipped
FROM check_results WHERE started_at > now() - interval '10 minutes'
ON CONFLICT DO NOTHING;
DROP FUNCTION shippable;
DROP TABLE check_results;
ALTER TABLE check_results_by_day RENAME TO check_results;
ALTER TABLE check_results ENABLE ROW LEVEL SECURITY;
ALTER TABLE check_results FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON check_results
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);
GRANT SELECT ON check_results TO monitor_pruner;
CREATE FUNCTION shippable(after uuid, upto uuid, n int) RETURNS SETOF check_results
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $f$
    SELECT * FROM check_results WHERE id > after AND id <= upto ORDER BY id LIMIT n
$f$;
GRANT CREATE ON SCHEMA public TO monitor_pruner;
ALTER FUNCTION shippable OWNER TO monitor_pruner;
REVOKE CREATE ON SCHEMA public FROM monitor_pruner;
REVOKE ALL ON FUNCTION shippable FROM PUBLIC;
GRANT EXECUTE ON FUNCTION shippable TO monitor_app;
COMMIT;
-- +goose StatementEnd

-- +goose Down
SELECT 'check_results stays partitioned: a copy back would be another migration';
