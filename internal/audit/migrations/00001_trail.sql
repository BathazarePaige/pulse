-- +goose Up
-- Every organization's audit trail: one row per entry, in the order the
-- entries arrived here. A row is written once, and never changed or removed.
CREATE TABLE entries (
    id          uuid PRIMARY KEY, -- the event's own ID, so an entry is kept once
    tenant_id   uuid NOT NULL,
    seq         bigint NOT NULL CHECK (seq > 0),
    occurred_at timestamptz NOT NULL, -- when it happened, in the service that did it
    recorded_at timestamptz NOT NULL DEFAULT now(),
    -- Copies of four fields of the body, for the filters. What we show is the body.
    action      text NOT NULL,
    actor_id    text NOT NULL,
    actor_name  text NOT NULL,
    target_id   text NOT NULL,
    body        bytea NOT NULL, -- the entry, as the exact bytes we hashed
    prev_hash   bytea NOT NULL,
    hash        bytea NOT NULL,
    UNIQUE (tenant_id, seq)
);

CREATE INDEX entries_actor_idx ON entries (tenant_id, actor_id, seq);
CREATE INDEX entries_action_idx ON entries (tenant_id, action, seq);

ALTER TABLE entries ENABLE ROW LEVEL SECURITY;
ALTER TABLE entries FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON entries
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

-- The service adds entries and reads them, and that's all it may do.
REVOKE UPDATE, DELETE, TRUNCATE ON entries FROM audit_app;

-- And a role that may do more still can't: a row that's written stays written.
-- +goose StatementBegin
CREATE FUNCTION entries_only_grow() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    RAISE EXCEPTION 'audit entries are never changed or removed'
        USING ERRCODE = 'insufficient_privilege';
END
$$;
-- +goose StatementEnd

CREATE TRIGGER entries_only_grow BEFORE UPDATE OR DELETE ON entries
    FOR EACH ROW EXECUTE FUNCTION entries_only_grow();
CREATE TRIGGER entries_never_emptied BEFORE TRUNCATE ON entries
    FOR EACH STATEMENT EXECUTE FUNCTION entries_only_grow();

-- Each organization's newest entry. Every append locks its row, so entries
-- join an organization's chain one at a time. Only IDs, a number and a hash:
-- no row policy, so the jobs that verify and sign can find every trail.
CREATE TABLE heads (
    tenant_id uuid PRIMARY KEY,
    seq       bigint NOT NULL,
    hash      bytea NOT NULL
);

-- Our signature on a trail's newest entry, now and then, with a key the
-- database doesn't hold. Kept, and given to the customer with every export.
CREATE TABLE checkpoints (
    id        uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id uuid NOT NULL,
    seq       bigint NOT NULL,
    hash      bytea NOT NULL,
    signed_at timestamptz NOT NULL,
    key_id    text NOT NULL,
    signature bytea NOT NULL
);

CREATE INDEX checkpoints_tenant_idx ON checkpoints (tenant_id, seq);

ALTER TABLE checkpoints ENABLE ROW LEVEL SECURITY;
ALTER TABLE checkpoints FORCE ROW LEVEL SECURITY;
CREATE POLICY tenant_isolation ON checkpoints
    USING (tenant_id = current_setting('app.tenant_id')::uuid)
    WITH CHECK (tenant_id = current_setting('app.tenant_id')::uuid);

REVOKE UPDATE, DELETE, TRUNCATE ON checkpoints FROM audit_app;

-- Events this service has handled, and the ones it publishes: reading and
-- exporting a trail is in the trail too.
CREATE TABLE processed_events (
    consumer     text NOT NULL,
    event_id     uuid NOT NULL,
    processed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

CREATE TABLE outbox (
    id           uuid PRIMARY KEY DEFAULT uuidv7(),
    tenant_id    uuid NOT NULL,
    type         text NOT NULL,
    payload      bytea NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    published_at timestamptz
);

CREATE INDEX outbox_waiting_idx ON outbox (id) WHERE published_at IS NULL;

REVOKE UPDATE, DELETE ON outbox FROM audit_app;
GRANT UPDATE (published_at) ON outbox TO audit_app;

-- +goose Down
DROP TABLE outbox;
DROP TABLE processed_events;
DROP TABLE checkpoints;
DROP TABLE heads;
DROP TABLE entries;
DROP FUNCTION entries_only_grow();
