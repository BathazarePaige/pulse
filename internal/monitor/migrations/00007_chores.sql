-- +goose Up
-- Chores that one copy of the service does now and then, like clearing out old
-- rows. A chore is claimed like a turn: whoever moves its due time on does it.
CREATE TABLE chores (
    name   text PRIMARY KEY,
    every  interval NOT NULL,
    due_at timestamptz NOT NULL DEFAULT now()
);

INSERT INTO chores (name, every) VALUES ('sweep', interval '1 minute');

-- The service may not delete from the outbox, so an event can't vanish before
-- it's sent. This deletes rows that went out a while ago, a batch at a time,
-- with the owner's rights.
-- +goose StatementBegin
CREATE FUNCTION prune_outbox(keep interval, batch integer) RETURNS integer
LANGUAGE sql SECURITY DEFINER SET search_path = public AS $$
    WITH gone AS (
        DELETE FROM outbox WHERE id IN (
            SELECT id FROM outbox WHERE published_at < now() - keep ORDER BY id LIMIT batch
        )
        RETURNING id
    )
    SELECT count(*)::integer FROM gone;
$$;
-- +goose StatementEnd

REVOKE ALL ON FUNCTION prune_outbox FROM PUBLIC;
GRANT EXECUTE ON FUNCTION prune_outbox TO monitor_app;

-- +goose Down
DROP FUNCTION prune_outbox;
DROP TABLE chores;
