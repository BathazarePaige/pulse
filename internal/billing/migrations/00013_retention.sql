-- +goose Up
-- How long billing keeps each kind of data, the way the database enforces it:
-- prune refuses to delete a row any sooner than this, whoever asks. The
-- service's policy in code says the same, and a test checks they agree.
CREATE TABLE retention (
    table_name  text PRIMARY KEY,
    column_name text NOT NULL, -- the time that dates a row
    keep        interval NOT NULL
);
REVOKE INSERT, UPDATE, DELETE, TRUNCATE ON retention FROM billing_app;
INSERT INTO retention (table_name, column_name, keep) VALUES
    ('provider_events', 'received_at', '45 days'),
    ('processed_events', 'processed_at', '45 days'),
    ('outbox', 'published_at', '1 day');

-- The one way across tenants. billing_pruner skips the row policy, so it may
-- only read and delete these tables, and only inside prune.
GRANT SELECT ON retention TO billing_pruner;
GRANT SELECT, DELETE ON provider_events, processed_events, outbox TO billing_pruner;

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

-- The function runs as billing_pruner, and the service may only call it.
GRANT CREATE ON SCHEMA public TO billing_pruner;
ALTER FUNCTION prune OWNER TO billing_pruner;
REVOKE CREATE ON SCHEMA public FROM billing_pruner;
REVOKE ALL ON FUNCTION prune FROM PUBLIC;
GRANT EXECUTE ON FUNCTION prune TO billing_app;

-- +goose Down
DROP FUNCTION prune;
REVOKE SELECT, DELETE ON provider_events, processed_events, outbox FROM billing_pruner;
DROP TABLE retention;
