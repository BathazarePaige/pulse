-- +goose Up
-- Monitor keeps a week of checks: what the product reads a row at a time,
-- like a monitor's latest checks, and the answer to a check run now. The
-- long history is analytics'. Old days go whole, a partition at a time.
INSERT INTO retention (table_name, column_name, keep) VALUES ('check_results', 'due_at', '7 days');

-- rotate_partitions makes sure target has a partition for each of the next
-- seven days, and drops each one that ends more than keep ago. It returns
-- how many rows went. It runs as the owner, who may drop them, and only for
-- a table that's partitioned by day with a rule, and never sooner than it.
-- +goose StatementBegin
CREATE FUNCTION rotate_partitions(target text, keep interval) RETURNS bigint
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
DECLARE
    shortest interval;
    part     text;
    rows     bigint;
    dropped  bigint := 0;
BEGIN
    SELECT r.keep INTO shortest FROM retention r WHERE r.table_name = target;
    IF NOT FOUND THEN
        RAISE EXCEPTION 'retention: % has no rule', target;
    END IF;
    IF keep < shortest THEN
        RAISE EXCEPTION 'retention: % is kept at least %', target, shortest;
    END IF;
    FOR day IN 0..7 LOOP
        EXECUTE format('CREATE TABLE IF NOT EXISTS %I PARTITION OF %I FOR VALUES FROM (%L) TO (%L)',
            target || '_' || to_char(current_date + day, 'YYYYMMDD'), target, current_date + day,
            current_date + day + 1);
    END LOOP;
    -- A DROP needs the table to itself for a moment. Rather than make every
    -- check wait behind a long query, it gives up after two seconds.
    PERFORM set_config('lock_timeout', '2s', true);
    FOR part IN
        SELECT c.relname FROM pg_inherits i JOIN pg_class c ON c.oid = i.inhrelid
        WHERE i.inhparent = target::regclass ORDER BY c.relname
    LOOP
        -- A partition's name ends with its day.
        IF to_date(right(part, 8), 'YYYYMMDD') + 1 <= now() - keep THEN
            EXECUTE format('SELECT count(*) FROM %I', part) INTO rows;
            EXECUTE format('DROP TABLE %I', part);
            dropped := dropped + rows;
        END IF;
    END LOOP;
    RETURN dropped;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION rotate_partitions FROM PUBLIC;
GRANT EXECUTE ON FUNCTION rotate_partitions TO monitor_app;

-- +goose Down
DROP FUNCTION rotate_partitions;
DELETE FROM retention WHERE table_name = 'check_results';
