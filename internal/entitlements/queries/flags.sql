-- name: ListFlags :many
SELECT * FROM flags ORDER BY key;

-- name: LockFlag :one
-- The flag as it is, held until the transaction ends: two changes take turns.
SELECT * FROM flags WHERE key = $1 FOR UPDATE;

-- name: SetFlag :one
-- A change takes the next version, so it's newer than anything before it.
UPDATE flags
SET enabled = @enabled, percent = @percent, always_on = coalesce(@always_on::uuid[], '{}'),
    always_off = coalesce(@always_off::uuid[], '{}'), version = nextval('flag_versions')
WHERE key = @key
RETURNING *;

-- name: AddFlagChange :exec
INSERT INTO flag_changes (key, version, changed_by, reason, before, after)
VALUES ($1, $2, $3, $4, $5, $6);
