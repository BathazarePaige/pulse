-- +goose Up
-- When an organization is erased, its trail goes too: after the final export
-- it was offered, and through one narrow path. What stays is one record,
-- outside any trail, that the trail existed: its last entry's number and
-- hash, the newest checkpoint we signed, and when it was erased.
CREATE TABLE erased_trails (
    tenant_id  uuid PRIMARY KEY,
    seq        bigint NOT NULL,
    hash       bytea NOT NULL,
    checkpoint jsonb, -- the newest checkpoint, as it was signed
    erased_at  timestamptz NOT NULL DEFAULT now()
);
REVOKE UPDATE, DELETE, TRUNCATE ON erased_trails FROM audit_app;

-- The one exception to "never changed or removed": the entries of a trail
-- whose record is kept. A change is still refused, and so is everything else.
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION entries_only_grow() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    IF TG_OP = 'DELETE' THEN
        IF EXISTS (SELECT 1 FROM erased_trails WHERE tenant_id = OLD.tenant_id) THEN
            RETURN OLD;
        END IF;
    END IF;
    RAISE EXCEPTION 'audit entries are never changed or removed'
        USING ERRCODE = 'insufficient_privilege';
END
$$;
-- +goose StatementEnd

-- The path itself. The service's role still can't delete an entry. It can
-- call this, for a trail whose record it has written, a batch at a time.
-- +goose StatementBegin
CREATE FUNCTION erase_trail(tenant uuid, batch int) RETURNS int
LANGUAGE plpgsql SECURITY DEFINER SET search_path = public AS $$
DECLARE
    n int;
BEGIN
    IF NOT EXISTS (SELECT 1 FROM erased_trails WHERE tenant_id = tenant) THEN
        RAISE EXCEPTION 'a trail is erased only after its record is kept';
    END IF;
    PERFORM set_config('app.tenant_id', tenant::text, true);
    DELETE FROM checkpoints WHERE tenant_id = tenant;
    WITH gone AS (
        DELETE FROM entries WHERE id IN (
            SELECT id FROM entries WHERE tenant_id = tenant ORDER BY seq LIMIT batch
        )
        RETURNING id
    )
    SELECT count(*) INTO n FROM gone;
    IF n < batch THEN
        DELETE FROM heads WHERE tenant_id = tenant;
    END IF;
    RETURN n;
END
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION erase_trail FROM PUBLIC;
GRANT EXECUTE ON FUNCTION erase_trail TO audit_app;

-- And audit's own outbox, like every other service's.
-- +goose StatementBegin
CREATE FUNCTION erase_outbox(tenant uuid, batch int) RETURNS int
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
    WITH gone AS (
        DELETE FROM outbox WHERE id IN (
            SELECT id FROM outbox
            WHERE tenant_id = tenant AND published_at IS NOT NULL
            LIMIT batch
        )
        RETURNING id
    )
    SELECT count(*)::integer FROM gone;
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION erase_outbox FROM PUBLIC;
GRANT EXECUTE ON FUNCTION erase_outbox TO audit_app;

-- +goose Down
DROP FUNCTION erase_outbox;
DROP FUNCTION erase_trail;
-- +goose StatementBegin
CREATE OR REPLACE FUNCTION entries_only_grow() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit entries are never changed or removed'
        USING ERRCODE = 'insufficient_privilege';
END
$$;
-- +goose StatementEnd
DROP TABLE erased_trails;
