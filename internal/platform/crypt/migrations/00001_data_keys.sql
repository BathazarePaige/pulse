-- +goose Up
-- A service's data keys, one or more per tenant, each wrapped by a root key
-- that only the keeper holds. This database is kept apart from the data it
-- protects, and backed up apart from it, for the shortest time.
CREATE TABLE data_keys (
    tenant_id  uuid NOT NULL, -- the organization, or the nil UUID for Pulse itself
    version    int NOT NULL CHECK (version > 0),
    root_key   text NOT NULL, -- which root key wraps it
    wrapped    bytea NOT NULL, -- the data key, wrapped: useless without the keeper
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (tenant_id, version)
);
CREATE INDEX data_keys_root_key_idx ON data_keys (root_key);

-- +goose Down
DROP TABLE data_keys;
