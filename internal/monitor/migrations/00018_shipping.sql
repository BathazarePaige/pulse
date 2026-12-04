-- +goose Up
-- Where each shipment of checks to analytics has got to. A shipment sends
-- every check after after, in the order of their IDs. upto is the end of the
-- batch on its way, saved before it's sent, so a batch sent again after a
-- crash is exactly the same batch. history stops at until, where live began.
CREATE TABLE shipping (
    name  text PRIMARY KEY,
    after uuid NOT NULL,
    upto  uuid,
    until uuid
);
REVOKE INSERT, DELETE, TRUNCATE ON shipping FROM monitor_app;
WITH now AS (SELECT uuidv7() AS id)
INSERT INTO shipping (name, after, until)
SELECT 'live', id, NULL FROM now
UNION ALL
SELECT 'history', '00000000-0000-0000-0000-000000000000', id FROM now;

-- shippable is up to n checks of every tenant after after, up to and with
-- upto, in the order of their IDs. It runs as monitor_pruner, which can read
-- past the row policy, and the service may only call it.
CREATE FUNCTION shippable(after uuid, upto uuid, n int) RETURNS SETOF check_results
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
    SELECT * FROM check_results WHERE id > after AND id <= upto ORDER BY id LIMIT n
$$;
GRANT SELECT ON check_results TO monitor_pruner;
GRANT CREATE ON SCHEMA public TO monitor_pruner;
ALTER FUNCTION shippable OWNER TO monitor_pruner;
REVOKE CREATE ON SCHEMA public FROM monitor_pruner;
REVOKE ALL ON FUNCTION shippable FROM PUBLIC;
GRANT EXECUTE ON FUNCTION shippable TO monitor_app;

-- +goose Down
DROP FUNCTION shippable;
REVOKE SELECT ON check_results FROM monitor_pruner;
DROP TABLE shipping;
