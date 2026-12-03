-- +goose Up
-- Erasing an organization: billing keeps its invoices, and deletes the rest.
-- The service's role can't delete from its outbox. When an organization is
-- erased, this is the one way: the events it published, a batch at a time.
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
GRANT EXECUTE ON FUNCTION erase_outbox TO billing_app;

-- +goose Down
DROP FUNCTION erase_outbox;
