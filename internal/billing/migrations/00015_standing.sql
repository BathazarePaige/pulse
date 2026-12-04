-- +goose Up
-- Every organization with a subscription, a page at a time, across tenants:
-- for billing to say where each one stands. It returns IDs and nothing else,
-- and runs as billing_pruner, the one role that skips the row policy.
GRANT SELECT (tenant_id) ON subscriptions TO billing_pruner;

-- +goose StatementBegin
CREATE FUNCTION subscribed(after uuid, n int) RETURNS SETOF uuid
LANGUAGE sql STABLE SECURITY DEFINER SET search_path = public AS $$
    SELECT DISTINCT tenant_id FROM subscriptions WHERE tenant_id > after ORDER BY tenant_id LIMIT n
$$;
-- +goose StatementEnd

GRANT CREATE ON SCHEMA public TO billing_pruner;
ALTER FUNCTION subscribed OWNER TO billing_pruner;
REVOKE CREATE ON SCHEMA public FROM billing_pruner;
REVOKE ALL ON FUNCTION subscribed FROM PUBLIC;
GRANT EXECUTE ON FUNCTION subscribed TO billing_app;

-- +goose Down
DROP FUNCTION subscribed;
REVOKE SELECT (tenant_id) ON subscriptions FROM billing_pruner;
