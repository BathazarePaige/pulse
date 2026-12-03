-- +goose Up
-- How long monitor keeps each kind of data, the way the database enforces it:
-- prune refuses to delete a row any sooner than this, whoever asks. The
-- service's policy in code says the same, and a test checks they agree.
CREATE TABLE retention (
    table_name  text PRIMARY KEY,
    column_name text NOT NULL, -- the time that dates a row
    keep        interval NOT NULL
);
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON retention FROM monitor_app;
INSERT INTO retention (table_name, column_name, keep) VALUES
    ('idempotency_keys', 'created_at', '25 hours'),
    ('processed_events', 'processed_at', '45 days');

-- The one way across tenants. monitor_pruner skips the row policy, so it may
-- only read and delete these tables, and only inside prune.
GRANT SELECT ON retention TO monitor_pruner;
GRANT SELECT, DELETE ON idempotency_keys, processed_events TO monitor_pruner;

-- prune deletes up to batch rows of target that are older than keep, from
-- every tenant at once. A table with no rule, or a keep shorter than its
-- rule's, is refused.
-- +goose StatementBegin
CREATE FUNCTION prune(target text, keep interval, batch int) RETURNS int
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
DECLARE
    dated    text;
    shortest interval;
    n        int;
BEGIN
    SELECT r.column_name, r.keep INTO dated, shortest FROM retention r WHERE r.table_name = target;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'retention: % has no rule', target;
    END IF;
    IF keep < shortest THEN
        RAISE EXCEPTION 'retention: % is kept at least %', target, shortest;
    END IF;
    EXECUTE format('DELETE FROM %I WHERE ctid IN (SELECT ctid FROM %I WHERE %I < now() - $1 LIMIT $2)',
        target, target, dated) USING keep, batch;
    GET DIAGNOSTICS n = ROW_COUNT;
    RETURN n;
END
$$;
-- +goose StatementEnd

-- The function runs as monitor_pruner, and the service may only call it.
GRANT CREATE ON SCHEMA public TO monitor_pruner;
ALTER FUNCTION prune OWNER TO monitor_pruner;
REVOKE CREATE ON SCHEMA public FROM monitor_pruner;
REVOKE ALL ON FUNCTION prune FROM PUBLIC;
GRANT EXECUTE ON FUNCTION prune TO monitor_app;

-- +goose Down
DROP FUNCTION prune;
REVOKE SELECT, DELETE ON idempotency_keys, processed_events FROM monitor_pruner;
DROP TABLE retention;
